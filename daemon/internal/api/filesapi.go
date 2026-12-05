package api

import (
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"blockhost/daemon/internal/files"
	"blockhost/daemon/internal/jobs"
)

func (a *API) root(w http.ResponseWriter, r *http.Request) (*files.Root, bool) {
	dir, err := a.Servers.Dir(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return nil, false
	}
	root, err := files.New(dir)
	if err != nil {
		writeErr(w, err)
		return nil, false
	}
	root.SetOwner(a.Servers.Owner())
	return root, true
}

func attachment(name string) string {
	return mime.FormatMediaType("attachment", map[string]string{"filename": name})
}

func (a *API) listFiles(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	p := files.Clean(r.URL.Query().Get("path"))
	entries, err := root.List(p)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "entries": entries})
}

func (a *API) readFile(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	text, err := root.ReadText(r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": text})
}

func (a *API) writeFile(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := root.WriteText(r.URL.Query().Get("path"), req.Content); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) downloadFile(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	rel := files.Clean(r.URL.Query().Get("path"))
	f, info, err := root.Open(rel)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer f.Close()
	name := path.Base(rel)
	if rel == "" {
		cfgName := "server"
		if v, err := a.Servers.Get(r.PathValue("id")); err == nil {
			cfgName = v.Name
		}
		name = cfgName
	}
	if info.IsDir() {
		dir, _ := root.Resolve(rel)
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", attachment(name+".zip"))
		w.Header().Set("Cache-Control", "no-store")
		files.ZipDir(w, dir, name, nil)
		return
	}
	w.Header().Set("Content-Disposition", attachment(name))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, info.ModTime(), f)
}

const maxChunk = 16 << 20

func (a *API) uploadChunk(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	offset, err1 := strconv.ParseInt(q.Get("offset"), 10, 64)
	total, err2 := strconv.ParseInt(q.Get("total"), 10, 64)
	if err1 != nil || err2 != nil || offset < 0 || total < 0 || offset > total {
		writeError(w, http.StatusBadRequest, "invalid offset or total")
		return
	}
	if r.ContentLength > maxChunk {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("chunks may be at most %d bytes", maxChunk))
		return
	}
	body := http.MaxBytesReader(w, r.Body, maxChunk)
	received, err := root.UploadChunk(q.Get("path"), offset, total, io.Reader(body))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"received": received, "done": received == total})
}

func (a *API) mkdir(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := root.Mkdir(req.Path); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) renameFile(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := root.Rename(req.From, req.To); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deleteFiles(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	var req struct {
		Paths []string `json:"paths"`
	}
	if !decode(w, r, &req) {
		return
	}
	for _, p := range req.Paths {
		if err := root.Delete(p); err != nil {
			writeErr(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) extract(w http.ResponseWriter, r *http.Request) {
	root, ok := a.root(w, r)
	if !ok {
		return
	}
	var req struct {
		Path string `json:"path"`
		Dest string `json:"dest"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !strings.HasSuffix(strings.ToLower(req.Path), ".zip") {
		writeError(w, http.StatusBadRequest, "only .zip files can be extracted")
		return
	}
	dest := req.Dest
	if dest == "" {
		dest = path.Dir(files.Clean(req.Path))
	}
	id := r.PathValue("id")
	j := a.Jobs.Start("extract", id, "Extract "+path.Base(req.Path), func(j *jobs.Job) error {
		n, err := root.Extract(req.Path, dest, j.Log)
		if err == nil {
			j.Log(fmt.Sprintf("Extracted %d files.", n))
		}
		return err
	})
	writeJSON(w, http.StatusAccepted, j.View(0))
}
