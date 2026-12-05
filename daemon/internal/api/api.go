package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"blockhost/daemon/internal/servers"
	"blockhost/daemon/internal/stats"
	"blockhost/daemon/internal/store"
)

type API struct {
	Version  string
	Servers  *servers.Manager
	Stats    *stats.Sampler
	Store    *store.Store
	Web      fs.FS
	Dev      bool
	upgrader websocket.Upgrader
}

func (a *API) Handler() http.Handler {
	a.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 16384,
		CheckOrigin:     a.checkOrigin,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/discover", a.discover)
	mux.HandleFunc("GET /api/system", a.system)
	mux.HandleFunc("GET /api/stats", a.stats)
	mux.HandleFunc("GET /api/stats/history", a.hostHistory)
	mux.HandleFunc("GET /api/versions/{type}", a.versions)
	mux.HandleFunc("GET /api/servers", a.listServers)
	mux.HandleFunc("POST /api/servers", a.createServer)
	mux.HandleFunc("GET /api/servers/{id}", a.getServer)
	mux.HandleFunc("DELETE /api/servers/{id}", a.deleteServer)
	mux.HandleFunc("POST /api/servers/{id}/{action}", a.serverAction)
	mux.HandleFunc("GET /api/servers/{id}/history", a.serverHistory)
	mux.HandleFunc("GET /api/servers/{id}/console", a.console)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", a.static())
	return logRequests(mux)
}

func (a *API) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || a.Dev {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/") {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		h.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeErr(w http.ResponseWriter, err error) {
	var e *servers.Error
	if errors.As(err, &e) {
		writeError(w, e.Code, e.Msg)
		return
	}
	log.Printf("error: %v", err)
	writeError(w, http.StatusInternalServerError, err.Error())
}

func (a *API) discover(w http.ResponseWriter, r *http.Request) {
	h := a.Stats.Current()
	writeJSON(w, http.StatusOK, map[string]any{
		"service":  "blockhost",
		"version":  a.Version,
		"hostname": h.Hostname,
	})
}

func (a *API) system(w http.ResponseWriter, r *http.Request) {
	h := a.Stats.Current()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  a.Version,
		"hostname": h.Hostname,
		"os":       h.OS,
		"kernel":   h.Kernel,
		"cpuModel": h.CPUModel,
		"cores":    h.Cores,
		"memTotal": h.MemTotal,
	})
}

func (a *API) stats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Stats.Current())
}

func historyRange(r *http.Request) (int64, int64) {
	minutes, _ := strconv.Atoi(r.URL.Query().Get("minutes"))
	if minutes <= 0 {
		minutes = 60
	}
	if minutes > 7*24*60 {
		minutes = 7 * 24 * 60
	}
	since := time.Now().Add(-time.Duration(minutes) * time.Minute).Unix()
	step := int64(minutes) * 60 / 120
	if step < 10 {
		step = 10
	}
	return since, step
}

func (a *API) hostHistory(w http.ResponseWriter, r *http.Request) {
	since, step := historyRange(r)
	h, err := a.Store.HostHistory(since, step)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"step": step, "points": h})
}

func (a *API) serverHistory(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Servers.Get(id); err != nil {
		writeErr(w, err)
		return
	}
	since, step := historyRange(r)
	h, err := a.Store.ServerHistory(id, since, step)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"step": step, "points": h})
}

func (a *API) versions(w http.ResponseWriter, r *http.Request) {
	p, ok := a.Servers.Providers()[r.PathValue("type")]
	if !ok {
		writeError(w, http.StatusNotFound, "unknown server type")
		return
	}
	v, err := p.Versions(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not fetch versions: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) listServers(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Servers.List())
}

func (a *API) getServer(w http.ResponseWriter, r *http.Request) {
	v, err := a.Servers.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) createServer(w http.ResponseWriter, r *http.Request) {
	var req servers.CreateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	v, err := a.Servers.Create(req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (a *API) deleteServer(w http.ResponseWriter, r *http.Request) {
	if err := a.Servers.Delete(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) serverAction(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "start":
		err = a.Servers.Start(id)
	case "stop":
		err = a.Servers.Stop(id)
	case "restart":
		err = a.Servers.Restart(id)
	case "kill":
		err = a.Servers.Kill(id)
	case "install":
		err = a.Servers.Install(id)
	case "command":
		var body struct {
			Command string `json:"command"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&body) != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		err = a.Servers.Command(id, body.Command)
	default:
		writeError(w, http.StatusNotFound, "unknown action")
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	v, err := a.Servers.Get(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

type wsOut struct {
	Type  string   `json:"t"`
	Data  string   `json:"d,omitempty"`
	Lines []string `json:"lines,omitempty"`
}

func (a *API) console(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	con, err := a.Servers.Console(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	conn, err := a.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	backlog, ch, cancel := con.Subscribe()
	defer cancel()

	out := make(chan wsOut, 16)
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn.SetReadLimit(1 << 14)
		for {
			var msg struct {
				Type string `json:"t"`
				Data string `json:"d"`
			}
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			if msg.Type == "cmd" {
				if err := a.Servers.Command(id, msg.Data); err != nil {
					select {
					case out <- wsOut{Type: "error", Data: err.Error()}:
					default:
					}
				}
			}
		}
	}()

	write := func(v wsOut) bool {
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteJSON(v) == nil
	}
	v, err := a.Servers.Get(id)
	if err != nil {
		return
	}
	if !write(wsOut{Type: "backlog", Lines: backlog}) || !write(wsOut{Type: "state", Data: string(v.State)}) {
		return
	}
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-done:
			return
		case e, ok := <-ch:
			if !ok {
				return
			}
			if !write(wsOut{Type: e.Type, Data: e.Data}) {
				return
			}
		case m := <-out:
			if !write(m) {
				return
			}
		case <-ping.C:
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if conn.WriteMessage(websocket.PingMessage, nil) != nil {
				return
			}
		}
	}
}

func (a *API) static() http.Handler {
	files := http.FileServerFS(a.Web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(a.Web, p); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if _, err := fs.Stat(a.Web, "index.html"); err != nil {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte("BlockHost web UI is not built. Run `make web` and rebuild the daemon, or use the Vite dev server.\n"))
				return
			}
			r.URL.Path = "/"
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
