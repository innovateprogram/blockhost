package api

import (
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"

	"blockhost/daemon/internal/servers"
)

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
	if !decode(w, r, &req) {
		return
	}
	v, err := a.Servers.Create(req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (a *API) updateServer(w http.ResponseWriter, r *http.Request) {
	var req servers.UpdateRequest
	if !decode(w, r, &req) {
		return
	}
	v, err := a.Servers.Update(r.PathValue("id"), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) deleteServer(w http.ResponseWriter, r *http.Request) {
	if err := a.Servers.Delete(r.PathValue("id"), r.URL.Query().Get("backups") == "delete"); err != nil {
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
		if !decode(w, r, &body) {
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

func (a *API) serverJobs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.Servers.Get(id); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.Jobs.List(id))
}

func (a *API) getProperties(w http.ResponseWriter, r *http.Request) {
	p, err := a.Servers.Properties(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) putProperties(w http.ResponseWriter, r *http.Request) {
	var values map[string]string
	if !decode(w, r, &values) {
		return
	}
	if err := a.Servers.SetProperties(r.PathValue("id"), values); err != nil {
		writeErr(w, err)
		return
	}
	a.getProperties(w, r)
}

func (a *API) getPlayers(w http.ResponseWriter, r *http.Request) {
	p, err := a.Servers.PlayerList(r.PathValue("id"), r.PathValue("list"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) addPlayer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	p, err := a.Servers.PlayerListChange(r.Context(), r.PathValue("id"), r.PathValue("list"), req.Name, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) removePlayer(w http.ResponseWriter, r *http.Request) {
	p, err := a.Servers.PlayerListChange(r.Context(), r.PathValue("id"), r.PathValue("list"), r.PathValue("name"), false)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) pregen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Radius int `json:"radius"`
	}
	if !decode(w, r, &req) {
		return
	}
	j, err := a.Servers.StartPregen(r.PathValue("id"), req.Radius)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) listPlugins(w http.ResponseWriter, r *http.Request) {
	l, err := a.Servers.Plugins(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (a *API) searchPlugins(w http.ResponseWriter, r *http.Request) {
	off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	res, err := a.Servers.SearchPlugins(r.Context(), r.PathValue("id"), r.URL.Query().Get("q"), off)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *API) installPlugin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
	}
	if !decode(w, r, &req) {
		return
	}
	j, err := a.Servers.InstallPlugin(r.PathValue("id"), req.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) updatePlugins(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Files []string `json:"files"`
	}
	if !decode(w, r, &req) {
		return
	}
	j, err := a.Servers.UpdatePlugins(r.PathValue("id"), req.Files)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) setPlugin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := a.Servers.SetPluginEnabled(r.PathValue("id"), r.PathValue("file"), req.Enabled); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) removePlugin(w http.ResponseWriter, r *http.Request) {
	if err := a.Servers.RemovePlugin(r.PathValue("id"), r.PathValue("file")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) getCrossplay(w http.ResponseWriter, r *http.Request) {
	st, err := a.Servers.Crossplay(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *API) setCrossplay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	j, err := a.Servers.StartCrossplay(r.PathValue("id"), req.Enabled)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) cancelPregen(w http.ResponseWriter, r *http.Request) {
	if err := a.Servers.CancelPregen(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listBackups(w http.ResponseWriter, r *http.Request) {
	b, err := a.Servers.Backups(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (a *API) createBackup(w http.ResponseWriter, r *http.Request) {
	j, err := a.Servers.StartBackup(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) getSchedule(w http.ResponseWriter, r *http.Request) {
	s, err := a.Servers.Schedule(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (a *API) putSchedule(w http.ResponseWriter, r *http.Request) {
	var s servers.BackupSchedule
	if !decode(w, r, &s) {
		return
	}
	s, err := a.Servers.SetSchedule(r.PathValue("id"), s)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (a *API) downloadBackup(w http.ResponseWriter, r *http.Request) {
	p, err := a.Servers.BackupPath(r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Disposition", attachment(r.PathValue("name")))
	w.Header().Set("Content-Type", "application/zip")
	http.ServeFile(w, r, p)
}

func (a *API) deleteBackup(w http.ResponseWriter, r *http.Request) {
	if err := a.Servers.DeleteBackup(r.PathValue("id"), r.PathValue("name")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) restoreBackup(w http.ResponseWriter, r *http.Request) {
	j, err := a.Servers.StartRestore(r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j.View(0))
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
	defer a.Activity.Open()()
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

func (a *API) getPublic(w http.ResponseWriter, r *http.Request) {
	st, err := a.Servers.Public(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *API) putPublic(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	st, err := a.Servers.SetPublic(r.PathValue("id"), req.Enabled)
	if err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("server %s internet access=%v by %s", r.PathValue("id"), req.Enabled, clientIP(r))
	writeJSON(w, http.StatusOK, st)
}

func (a *API) checkPublic(w http.ResponseWriter, r *http.Request) {
	st, err := a.Servers.RecheckPublic(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}
