package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"blockhost/daemon/internal/auth"
	"blockhost/daemon/internal/ddns"
	"blockhost/daemon/internal/files"
	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/notify"
	"blockhost/daemon/internal/offsite"
	"blockhost/daemon/internal/servers"
	"blockhost/daemon/internal/stats"
	"blockhost/daemon/internal/store"
	"blockhost/daemon/internal/system"
	"blockhost/daemon/internal/tasks"
	"blockhost/daemon/internal/update"
)

type API struct {
	DDNS        *ddns.Service
	Offsite     *offsite.Service
	Notify      *notify.Service
	Tasks       *tasks.Manager
	Updater     *update.Updater
	Version     string
	DataDir     string
	Servers     *servers.Manager
	Stats       *stats.Sampler
	Activity    *stats.Activity
	Store       *store.Store
	Auth        *auth.Auth
	Jobs        *jobs.Jobs
	Web         fs.FS
	Dev         bool
	Fingerprint string
	upgrader    websocket.Upgrader
}

type ctxKey int

const tokenKey ctxKey = 1

const cookieName = "bh_session"

func (a *API) Handler() http.Handler {
	a.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 16384,
		CheckOrigin:     a.checkOrigin,
	}
	mux := http.NewServeMux()
	pub := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) }
	priv := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, a.requireAuth(h)) }

	pub("GET /api/discover", a.discover)
	pub("GET /api/auth/state", a.authState)
	pub("POST /api/setup", a.setup)
	pub("GET /api/setup/timezones", a.timezones)
	pub("POST /api/auth/login", a.login)
	pub("POST /api/auth/pair", a.pair)
	priv("POST /api/auth/logout", a.logout)
	priv("PUT /api/auth/password", a.changePassword)
	priv("GET /api/tokens", a.listTokens)
	priv("DELETE /api/tokens/{tid}", a.revokeToken)
	priv("GET /api/prefs", a.getPrefs)
	priv("PUT /api/prefs", a.putPrefs)

	priv("GET /api/system", a.system)
	priv("GET /api/stats", a.stats)
	priv("GET /api/stats/history", a.hostHistory)
	priv("GET /api/system/settings", a.systemSettings)
	priv("GET /api/system/timezones", a.timezones)
	priv("PUT /api/system/hostname", a.setHostname)
	priv("PUT /api/system/timezone", a.setTimezone)
	priv("PUT /api/system/display", a.setDisplay)
	priv("PUT /api/system/ssh", a.setSSH)
	priv("GET /api/system/tailscale", a.getTailscale)
	priv("PUT /api/system/tailscale", a.setTailscale)
	priv("POST /api/system/tailscale/logout", a.tailscaleLogout)
	priv("PUT /api/system/samba", a.setSamba)
	priv("POST /api/system/update", a.systemUpdate)
	priv("GET /api/system/offsite", a.getOffsite)
	priv("PUT /api/system/offsite", a.setOffsite)
	priv("POST /api/system/offsite/test", a.testOffsite)
	priv("GET /api/system/notify", a.getNotify)
	priv("PUT /api/system/notify", a.setNotify)
	priv("POST /api/system/notify/test", a.testNotify)
	priv("GET /api/system/ddns", a.getDDNS)
	priv("PUT /api/system/ddns", a.setDDNS)
	priv("POST /api/system/ddns/update", a.updateDDNS)
	priv("GET /api/tasks", a.listTasks)
	priv("POST /api/tasks", a.createTask)
	priv("GET /api/tasks/{id}", a.getTask)
	priv("PUT /api/tasks/{id}", a.updateTask)
	priv("DELETE /api/tasks/{id}", a.deleteTask)
	priv("POST /api/tasks/{id}/run", a.runTask)
	priv("POST /api/tasks/{id}/stop", a.stopTask)
	priv("GET /api/system/blockhost-update", a.blockhostUpdate)
	priv("POST /api/system/blockhost-update/check", a.blockhostCheck)
	priv("PUT /api/system/blockhost-update/beta", a.blockhostBeta)
	priv("POST /api/system/blockhost-update/apply", a.blockhostApply)
	priv("POST /api/system/{action}", a.power)
	priv("PUT /api/system/browser", a.setBrowser)
	mux.Handle("GET /api/network", a.setupOrAuth(a.networkStatus))
	mux.Handle("GET /api/network/wifi", a.setupOrAuth(a.wifiStatus))
	mux.Handle("POST /api/network/wifi/scan", a.setupOrAuth(a.wifiScan))
	mux.Handle("POST /api/network/wifi/connect", a.setupOrAuth(a.wifiConnect))
	mux.Handle("POST /api/network/wifi/forget", a.setupOrAuth(a.wifiForget))
	priv("GET /api/jobs/{jid}", a.getJob)
	priv("GET /api/terminal", a.terminal)

	priv("GET /api/versions/{type}", a.versions)
	priv("GET /api/servers", a.listServers)
	priv("POST /api/servers", a.createServer)
	priv("GET /api/servers/{id}", a.getServer)
	priv("PATCH /api/servers/{id}", a.updateServer)
	priv("DELETE /api/servers/{id}", a.deleteServer)
	priv("POST /api/servers/{id}/{action}", a.serverAction)
	priv("GET /api/servers/{id}/history", a.serverHistory)
	priv("GET /api/servers/{id}/console", a.console)
	priv("GET /api/servers/{id}/jobs", a.serverJobs)
	priv("GET /api/servers/{id}/properties", a.getProperties)
	priv("PUT /api/servers/{id}/properties", a.putProperties)
	priv("GET /api/servers/{id}/players/{list}", a.getPlayers)
	priv("POST /api/servers/{id}/players/{list}", a.addPlayer)
	priv("DELETE /api/servers/{id}/players/{list}/{name}", a.removePlayer)
	priv("POST /api/servers/{id}/pregen", a.pregen)
	priv("GET /api/servers/{id}/crossplay", a.getCrossplay)
	priv("GET /api/servers/{id}/plugins", a.listPlugins)
	priv("GET /api/servers/{id}/plugins/search", a.searchPlugins)
	priv("POST /api/servers/{id}/plugins", a.installPlugin)
	priv("POST /api/servers/{id}/plugins/update", a.updatePlugins)
	priv("PUT /api/servers/{id}/plugins/{file}", a.setPlugin)
	priv("DELETE /api/servers/{id}/plugins/{file}", a.removePlugin)
	priv("PUT /api/servers/{id}/crossplay", a.setCrossplay)
	priv("GET /api/servers/{id}/public", a.getPublic)
	priv("PUT /api/servers/{id}/public", a.putPublic)
	priv("POST /api/servers/{id}/public/check", a.checkPublic)
	priv("DELETE /api/servers/{id}/pregen", a.cancelPregen)

	priv("GET /api/servers/{id}/files", a.listFiles)
	priv("GET /api/servers/{id}/files/content", a.readFile)
	priv("PUT /api/servers/{id}/files/content", a.writeFile)
	priv("GET /api/servers/{id}/files/download", a.downloadFile)
	priv("PUT /api/servers/{id}/files/upload", a.uploadChunk)
	priv("POST /api/servers/{id}/files/mkdir", a.mkdir)
	priv("POST /api/servers/{id}/files/rename", a.renameFile)
	priv("POST /api/servers/{id}/files/delete", a.deleteFiles)
	priv("POST /api/servers/{id}/files/extract", a.extract)

	priv("GET /api/servers/{id}/backups", a.listBackups)
	priv("POST /api/servers/{id}/backups", a.createBackup)
	priv("GET /api/servers/{id}/backups/schedule", a.getSchedule)
	priv("PUT /api/servers/{id}/backups/schedule", a.putSchedule)
	priv("GET /api/servers/{id}/backups/{name}", a.downloadBackup)
	priv("DELETE /api/servers/{id}/backups/{name}", a.deleteBackup)
	priv("POST /api/servers/{id}/backups/{name}/restore", a.restoreBackup)

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
	mux.Handle("/", a.static())
	return securityHeaders(logRequests(a.browserGate(mux)))
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		h.ServeHTTP(w, r)
	})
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

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func (a *API) requireAuth(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.Auth.SetupDone() {
			writeError(w, http.StatusForbidden, "setup is not finished")
			return
		}
		plain := bearer(r)
		viaCookie := false
		if plain == "" {
			if c, err := r.Cookie(cookieName); err == nil {
				plain = c.Value
				viaCookie = true
			}
		}
		t, ok := a.Auth.Verify(plain)
		if !ok {
			writeError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		if viaCookie && r.Method != http.MethodGet && r.Method != http.MethodHead && !a.checkOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		a.Activity.Touch()
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), tokenKey, t)))
	})
}

func currentToken(r *http.Request) store.Token {
	t, _ := r.Context().Value(tokenKey).(store.Token)
	return t
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(r *http.Request) bool {
	ip := net.ParseIP(clientIP(r))
	return ip != nil && ip.IsLoopback()
}

func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasSuffix(r.URL.Path, "/files/upload") {
			log.Printf("%s %s %s", clientIP(r), r.Method, r.URL.Path)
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
	var se *system.Error
	var oe *files.OffsetError
	switch {
	case errors.As(err, &e):
		writeError(w, e.Code, e.Msg)
	case errors.As(err, &oe):
		writeJSON(w, http.StatusConflict, map[string]any{"error": oe.Error(), "expected": oe.Expected})
	case errors.As(err, &se):
		writeError(w, http.StatusBadGateway, se.Msg)
	case errors.Is(err, system.ErrNotRoot):
		writeError(w, http.StatusNotImplemented, err.Error())
	case errors.Is(err, files.ErrOutside), errors.Is(err, files.ErrBadName), errors.Is(err, files.ErrRoot):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, files.ErrNotText), errors.Is(err, files.ErrTooLarge):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, fs.ErrNotExist):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, fs.ErrExist):
		writeError(w, http.StatusConflict, "already exists")
	default:
		log.Printf("error: %v", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return false
	}
	return true
}

func (a *API) discover(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"service":     "blockhost",
		"version":     a.Version,
		"hostname":    system.Hostname(),
		"setupDone":   a.Auth.SetupDone(),
		"fingerprint": a.Fingerprint,
	})
}

func (a *API) system(w http.ResponseWriter, r *http.Request) {
	h := a.Stats.Current()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":  a.Version,
		"hostname": system.Hostname(),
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

func (a *API) getJob(w http.ResponseWriter, r *http.Request) {
	j, ok := a.Jobs.Get(r.PathValue("jid"))
	if !ok {
		writeError(w, http.StatusNotFound, "job not found")
		return
	}
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	writeJSON(w, http.StatusOK, j.View(from))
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
