package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"blockhost/daemon/internal/system"
)

func (a *API) setupOrAuth(h http.HandlerFunc) http.Handler {
	authed := a.requireAuth(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.Auth.SetupDone() && isLoopback(r) {
			a.Activity.Touch()
			h(w, r)
			return
		}
		authed.ServeHTTP(w, r)
	})
}

func (a *API) networkStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, system.Network())
}

func (a *API) wifiStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, system.WifiState(r.Context()))
}

func (a *API) wifiScan(w http.ResponseWriter, r *http.Request) {
	nets, err := system.WifiScan(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nets)
}

func (a *API) wifiConnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SSID     string `json:"ssid"`
		Password string `json:"password"`
		Hidden   bool   `json:"hidden"`
	}
	if !decode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
	defer cancel()
	st, err := system.WifiConnect(ctx, req.SSID, req.Password, req.Hidden)
	if err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("connected to Wi-Fi %q (requested by %s)", req.SSID, clientIP(r))
	writeJSON(w, http.StatusOK, st)
}

func (a *API) wifiForget(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SSID string `json:"ssid"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := system.WifiForget(r.Context(), req.SSID); err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("forgot Wi-Fi %q (requested by %s)", req.SSID, clientIP(r))
	writeJSON(w, http.StatusOK, system.WifiState(r.Context()))
}

const browserKey = "browser"

func (a *API) BrowserEnabled() bool {
	if !system.IsRoot() {
		return true
	}
	v, ok, _ := a.Store.Setting(browserKey)
	return ok && v == "on"
}

func (a *API) setBrowser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !system.IsRoot() {
		writeErr(w, system.ErrNotRoot)
		return
	}
	v := "off"
	if req.Enabled {
		v = "on"
	}
	if err := a.Store.SetSetting(browserKey, v); err != nil {
		writeErr(w, err)
		return
	}
	code := ""
	if !a.Auth.SetupDone() {
		code = a.Auth.SetupCode()
	}
	system.WriteIssue(code, req.Enabled)
	log.Printf("browser access %s by %s", v, clientIP(r))
	a.systemSettings(w, r)
}

func (a *API) browserGate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLoopback(r) || a.BrowserEnabled() {
			h.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.TLS == nil {
				writeError(w, http.StatusForbidden, "browser access is off; the BlockHost app connects over HTTPS")
				return
			}
			h.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(browserOffPage))
	})
}

const browserOffPage = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>BlockHost</title>
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#121212;color:#e6e6e6;font:14px/1.5 system-ui,sans-serif}
.card{max-width:440px;margin:24px;padding:32px;background:#1c1c1c;border:2px solid #2e2e2e}
.logo{display:grid;grid-template-columns:10px 10px;gap:2px;margin-bottom:24px}.logo i{width:10px;height:10px;background:#5fae3e}.logo i:nth-child(2){background:#e6e6e6}.logo i:nth-child(3){background:#8a8a8a}
h1{font:700 24px/32px ui-monospace,monospace;margin:0 0 12px}p{color:#8a8a8a;margin:0 0 12px}
</style></head><body><div class="card"><div class="logo"><i></i><i></i><i></i><i></i></div>
<h1>Browser access is off</h1>
<p>Manage this server with the BlockHost app on Windows, or on the server's own screen.</p>
<p>To use a browser, turn on Settings &gt; Browser access in the app.</p>
</div></body></html>
`
