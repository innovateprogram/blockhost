package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"

	"blockhost/daemon/internal/ddns"
	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/offsite"
	"blockhost/daemon/internal/system"
)

func (a *API) systemSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	writeJSON(w, http.StatusOK, map[string]any{
		"hostname":       system.Hostname(),
		"timezone":       system.Timezone(ctx),
		"root":           system.IsRoot(),
		"systemd":        system.HasSystemd(),
		"ssh":            system.ServiceState(ctx, system.SSHUnit),
		"sshPort":        system.SSHPort(),
		"samba":          system.ServiceState(ctx, system.SambaUnit),
		"sambaUser":      system.SambaUser,
		"rebootRequired": system.RebootRequired(),
		"fingerprint":    a.Fingerprint,
		"version":        a.Version,
		"dataDir":        a.DataDir,
		"display":        system.DisplayMode(),
		"screen":         system.Screen(ctx),
		"browser":        a.BrowserEnabled(),
		"serverMode":     a.Servers.Mode(),
	})
}

func (a *API) setDisplay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := system.SetDisplayMode(r.Context(), req.Mode); err != nil {
		writeErr(w, err)
		return
	}
	a.systemSettings(w, r)
}

func (a *API) timezones(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, system.Timezones())
}

func (a *API) setHostname(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hostname string `json:"hostname"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := system.SetHostname(r.Context(), req.Hostname); err != nil {
		writeErr(w, err)
		return
	}
	a.systemSettings(w, r)
}

func (a *API) setTimezone(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Timezone string `json:"timezone"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := system.SetTimezone(r.Context(), req.Timezone); err != nil {
		writeErr(w, err)
		return
	}
	a.systemSettings(w, r)
}

func (a *API) setSSH(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
		Port    int  `json:"port"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := system.SetSSH(r.Context(), req.Enabled, req.Port, a.Servers.UsedPorts()); err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("ssh enabled=%v port=%d by %s", req.Enabled, system.SSHPort(), clientIP(r))
	a.systemSettings(w, r)
}

func (a *API) offsiteView(r *http.Request) map[string]any {
	return map[string]any{"status": a.Offsite.Status(), "drives": offsite.Drives(r.Context())}
}

func (a *API) getOffsite(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.offsiteView(r))
}

func (a *API) setOffsite(w http.ResponseWriter, r *http.Request) {
	var c offsite.Config
	if !decode(w, r, &c) {
		return
	}
	if _, err := a.Offsite.Set(c); err != nil {
		var ve *offsite.ValidationError
		if errors.As(err, &ve) {
			writeError(w, http.StatusBadRequest, ve.Msg)
			return
		}
		writeErr(w, err)
		return
	}
	log.Printf("off-site backups set to %q by %s", c.Kind, clientIP(r))
	writeJSON(w, http.StatusOK, a.offsiteView(r))
}

func (a *API) testOffsite(w http.ResponseWriter, r *http.Request) {
	res, err := a.Offsite.Test(r.Context())
	if err != nil {
		var ve *offsite.ValidationError
		if errors.As(err, &ve) {
			writeError(w, http.StatusBadRequest, ve.Msg)
			return
		}
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *API) ddnsView(st ddns.Status) map[string]any {
	return map[string]any{"status": st, "providers": ddns.Providers}
}

func (a *API) getDDNS(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.ddnsView(a.DDNS.Status()))
}

func (a *API) setDDNS(w http.ResponseWriter, r *http.Request) {
	var c ddns.Config
	if !decode(w, r, &c) {
		return
	}
	if _, err := a.DDNS.Set(c); err != nil {
		var ve *ddns.ValidationError
		if errors.As(err, &ve) {
			writeError(w, http.StatusBadRequest, ve.Msg)
			return
		}
		writeErr(w, err)
		return
	}
	log.Printf("dynamic DNS set to %q by %s", c.Provider, clientIP(r))
	writeJSON(w, http.StatusOK, a.ddnsView(a.DDNS.Sync(r.Context(), true)))
}

func (a *API) updateDDNS(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.ddnsView(a.DDNS.Sync(r.Context(), true)))
}

func (a *API) getTailscale(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, system.TailscaleStatus(r.Context()))
}

func (a *API) setTailscale(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := system.SetTailscale(r.Context(), req.Enabled); err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("tailscale enabled=%v by %s", req.Enabled, clientIP(r))
	a.getTailscale(w, r)
}

func (a *API) tailscaleLogout(w http.ResponseWriter, r *http.Request) {
	if err := system.TailscaleLogout(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("tailscale signed out by %s", clientIP(r))
	a.getTailscale(w, r)
}

func (a *API) setSamba(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled  bool   `json:"enabled"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	var err error
	if req.Enabled {
		if a.throttled(w, r) {
			return
		}
		if !a.Auth.CheckPassword(req.Password) {
			a.Auth.Failed(clientIP(r))
			writeError(w, http.StatusUnauthorized, "wrong password")
			return
		}
		err = system.EnableSamba(r.Context(), filepath.Join(a.DataDir, "servers"), req.Password)
	} else {
		err = system.DisableSamba(r.Context())
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	log.Printf("samba enabled=%v by %s", req.Enabled, clientIP(r))
	a.systemSettings(w, r)
}

func (a *API) systemUpdate(w http.ResponseWriter, r *http.Request) {
	if j := a.Jobs.Active("update", "system"); j != nil {
		writeJSON(w, http.StatusAccepted, j.View(0))
		return
	}
	if !system.IsRoot() {
		writeErr(w, system.ErrNotRoot)
		return
	}
	j := a.Jobs.Start("update", "system", "System update", func(j *jobs.Job) error {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		return system.Upgrade(ctx, j.Log)
	})
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) blockhostUpdate(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.Updater.Status())
}

func (a *API) blockhostCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, a.Updater.Check(ctx))
}

func (a *API) blockhostBeta(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := a.Updater.SetBeta(req.Enabled); err != nil {
		writeErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, a.Updater.Check(ctx))
}

func (a *API) blockhostApply(w http.ResponseWriter, r *http.Request) {
	if j := a.Jobs.Active("update", "blockhost"); j != nil {
		writeJSON(w, http.StatusAccepted, j.View(0))
		return
	}
	if !a.Updater.Status().CanApply {
		writeError(w, http.StatusConflict, "updating BlockHost needs BlockHost OS")
		return
	}
	log.Printf("BlockHost update requested by %s", clientIP(r))
	j := a.Jobs.Start("update", "blockhost", "BlockHost update", func(j *jobs.Job) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		return a.Updater.Apply(ctx, j.Log)
	})
	writeJSON(w, http.StatusAccepted, j.View(0))
}

func (a *API) power(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "reboot" && action != "shutdown" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if !system.IsRoot() || !system.HasSystemd() {
		writeErr(w, system.ErrNotRoot)
		return
	}
	log.Printf("%s requested by %s", action, clientIP(r))
	w.WriteHeader(http.StatusAccepted)
	go func() {
		a.Servers.StopAll(60 * time.Second)
		if err := system.Power(context.Background(), action); err != nil {
			log.Printf("%s failed: %v", action, err)
		}
	}()
}

func shell() string {
	if s := os.Getenv("SHELL"); s != "" {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	for _, s := range []string{"/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	return "/bin/sh"
}

func (a *API) terminal(w http.ResponseWriter, r *http.Request) {
	conn, err := a.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	defer a.Activity.Open()()
	log.Printf("terminal opened from %s", clientIP(r))

	sh := shell()
	cmd := exec.Command(sh, shellArgs(sh, a.DataDir)...)
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/"
	}
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "HOME="+home)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 100, Rows: 30})
	if err != nil {
		conn.WriteMessage(websocket.TextMessage, []byte(`{"t":"error","d":"could not start a shell"}`))
		return
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			ptmx.Close()
			if cmd.Process != nil {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
				cmd.Process.Kill()
			}
		})
	}
	defer cleanup()
	go func() {
		cmd.Wait()
		cleanup()
	}()

	var wmu sync.Mutex
	write := func(typ int, b []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(typ, b)
	}
	write(websocket.BinaryMessage, []byte(terminalWelcome(a.Version, a.Servers.List(), swapLastLogin(a.DataDir, clientIP(r)))))
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				if write(websocket.BinaryMessage, buf[:n]) != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		write(websocket.TextMessage, []byte(`{"t":"exit"}`))
		conn.Close()
	}()

	conn.SetReadLimit(1 << 20)
	for {
		typ, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if typ == websocket.BinaryMessage {
			if _, err := ptmx.Write(data); err != nil {
				return
			}
			continue
		}
		var msg struct {
			Type string `json:"t"`
			Cols uint16 `json:"cols"`
			Rows uint16 `json:"rows"`
		}
		if json.Unmarshal(data, &msg) == nil && msg.Type == "resize" && msg.Cols > 0 && msg.Rows > 0 {
			pty.Setsize(ptmx, &pty.Winsize{Cols: msg.Cols, Rows: msg.Rows})
		}
	}
}
