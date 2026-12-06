package api

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blockhost/daemon/internal/auth"
	"blockhost/daemon/internal/system"
)

func (a *API) authState(w http.ResponseWriter, r *http.Request) {
	setup := a.Auth.SetupDone()
	authed := false
	if setup {
		plain := bearer(r)
		if plain == "" {
			if c, err := r.Cookie(cookieName); err == nil {
				plain = c.Value
			}
		}
		_, authed = a.Auth.Verify(plain)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"setupDone":     setup,
		"authenticated": authed,
		"needsCode":     !setup && !isLoopback(r),
		"hostname":      system.Hostname(),
		"timezone":      system.Timezone(r.Context()),
		"version":       a.Version,
	})
}

func (a *API) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
}

func (a *API) startSession(w http.ResponseWriter, r *http.Request) error {
	plain, _, err := a.Auth.Issue(auth.KindSession, userAgentName(r))
	if err != nil {
		return err
	}
	a.setCookie(w, r, plain, int(auth.SessionTTL/time.Second))
	return nil
}

func userAgentName(r *http.Request) string {
	ua := r.Header.Get("User-Agent")
	if len(ua) > 120 {
		ua = ua[:120]
	}
	return ua
}

func (a *API) throttled(w http.ResponseWriter, r *http.Request) bool {
	if ok, wait := a.Auth.Allowed(clientIP(r)); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("too many attempts, try again in %d seconds", int(wait.Seconds())+1))
		return true
	}
	return false
}

func (a *API) setup(w http.ResponseWriter, r *http.Request) {
	if a.Auth.SetupDone() {
		writeError(w, http.StatusConflict, "setup is already finished")
		return
	}
	if a.throttled(w, r) {
		return
	}
	var req struct {
		Password string `json:"password"`
		Hostname string `json:"hostname"`
		Timezone string `json:"timezone"`
		Code     string `json:"code"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !isLoopback(r) && !a.Auth.CheckSetupCode(req.Code) {
		a.Auth.Failed(clientIP(r))
		writeError(w, http.StatusForbidden, "wrong setup code")
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Hostname = strings.ToLower(strings.TrimSpace(req.Hostname))
	if req.Hostname != "" && !system.ValidHostname(req.Hostname) {
		writeError(w, http.StatusBadRequest, "hostname may only use a-z, 0-9 and dashes, up to 63 characters")
		return
	}
	if req.Timezone != "" && !system.ValidTimezone(req.Timezone) {
		writeError(w, http.StatusBadRequest, "unknown timezone")
		return
	}
	warnings := []string{}
	if req.Hostname != "" && req.Hostname != system.Hostname() {
		if err := system.SetHostname(r.Context(), req.Hostname); err != nil {
			warnings = append(warnings, "Hostname not changed: "+err.Error())
		}
	}
	if req.Timezone != "" && req.Timezone != system.Timezone(r.Context()) {
		if err := system.SetTimezone(r.Context(), req.Timezone); err != nil {
			warnings = append(warnings, "Timezone not changed: "+err.Error())
		}
	}
	if err := a.Auth.CompleteSetup(req.Password); err != nil {
		writeErr(w, err)
		return
	}
	if err := system.SyncPassword(r.Context(), req.Password); err != nil {
		warnings = append(warnings, "Console password not set: "+err.Error())
	}
	os.Remove(filepath.Join(a.DataDir, "setup-code"))
	system.WriteIssue("", a.BrowserEnabled())
	a.Auth.Succeeded(clientIP(r))
	if err := a.startSession(w, r); err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("setup finished from %s", clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings})
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.SetupDone() {
		writeError(w, http.StatusForbidden, "setup is not finished")
		return
	}
	if a.throttled(w, r) {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !a.Auth.CheckPassword(req.Password) {
		a.Auth.Failed(clientIP(r))
		log.Printf("failed login from %s", clientIP(r))
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	a.Auth.Succeeded(clientIP(r))
	if err := a.startSession(w, r); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *API) pair(w http.ResponseWriter, r *http.Request) {
	if !a.Auth.SetupDone() {
		writeError(w, http.StatusForbidden, "setup is not finished")
		return
	}
	if a.throttled(w, r) {
		return
	}
	var req struct {
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !a.Auth.CheckPassword(req.Password) {
		a.Auth.Failed(clientIP(r))
		log.Printf("failed pairing from %s", clientIP(r))
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	a.Auth.Succeeded(clientIP(r))
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Device at " + clientIP(r)
	}
	if len(name) > 64 {
		name = name[:64]
	}
	plain, t, err := a.Auth.Issue(auth.KindAPI, name)
	if err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("paired device %q from %s", name, clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"token": plain, "id": t.ID, "fingerprint": a.Fingerprint})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	t := currentToken(r)
	if t.Kind == auth.KindSession {
		a.Auth.Revoke(t.ID)
	}
	a.setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	if a.throttled(w, r) {
		return
	}
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !a.Auth.CheckPassword(req.Current) {
		a.Auth.Failed(clientIP(r))
		writeError(w, http.StatusUnauthorized, "current password is wrong")
		return
	}
	if err := a.Auth.SetPassword(req.New); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := system.SyncPassword(r.Context(), req.New); err != nil {
		log.Printf("password sync: %v", err)
	}
	a.Auth.RevokeSessions()
	if currentToken(r).Kind == auth.KindSession {
		if err := a.startSession(w, r); err != nil {
			writeErr(w, err)
			return
		}
	}
	log.Printf("admin password changed from %s", clientIP(r))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) listTokens(w http.ResponseWriter, r *http.Request) {
	t, err := a.Auth.Tokens()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (a *API) revokeToken(w http.ResponseWriter, r *http.Request) {
	ok, err := a.Auth.Revoke(r.PathValue("tid"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "device not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type prefs struct {
	Theme string `json:"theme"`
}

func (a *API) loadPrefs() prefs {
	p := prefs{Theme: "dark"}
	if v, ok, _ := a.Store.Setting("prefs"); ok {
		json.Unmarshal([]byte(v), &p)
	}
	return p
}

func (a *API) getPrefs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.loadPrefs())
}

func (a *API) putPrefs(w http.ResponseWriter, r *http.Request) {
	var p prefs
	if !decode(w, r, &p) {
		return
	}
	if p.Theme != "dark" && p.Theme != "light" {
		writeError(w, http.StatusBadRequest, "theme must be dark or light")
		return
	}
	b, _ := json.Marshal(p)
	if err := a.Store.SetSetting("prefs", string(b)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}
