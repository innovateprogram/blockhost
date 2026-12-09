package system

import (
	"context"
	"encoding/json"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const TailscaleUnit = "tailscaled"

type Tailscale struct {
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	State     string `json:"state"`
	AuthURL   string `json:"authURL,omitempty"`
	IP        string `json:"ip,omitempty"`
	Name      string `json:"name,omitempty"`
	Account   string `json:"account,omitempty"`
	Error     string `json:"error,omitempty"`
}

type tsStatus struct {
	BackendState string
	AuthURL      string
	Self         *struct {
		TailscaleIPs []string
		DNSName      string
		UserID       int64
		Online       bool
	}
	User map[string]struct {
		LoginName string
	}
}

var tsUp struct {
	sync.Mutex
	running bool
	err     string
}

func tailscaleBin() string {
	p, err := exec.LookPath("tailscale")
	if err != nil {
		return ""
	}
	return p
}

func TailscaleStatus(ctx context.Context) Tailscale {
	st := Tailscale{Installed: HasSystemd() && unitExists(TailscaleUnit) && tailscaleBin() != "", State: "off"}
	if !st.Installed {
		return st
	}
	st.Enabled = ServiceState(ctx, TailscaleUnit).Enabled
	if !st.Enabled {
		return st
	}
	tsUp.Lock()
	upRunning, upErr := tsUp.running, tsUp.err
	tsUp.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, tailscaleBin(), "status", "--json").Output()
	var s tsStatus
	if err != nil && len(out) == 0 || json.Unmarshal(out, &s) != nil {
		st.State = "starting"
		return st
	}
	switch s.BackendState {
	case "Running":
		st.State = "running"
	case "NeedsLogin", "NeedsMachineAuth":
		st.State = "login"
		if s.BackendState == "NeedsMachineAuth" {
			st.Error = "This server is waiting for approval in your Tailscale admin console."
		}
	case "Stopped":
		st.State = "stopped"
	default:
		st.State = "starting"
	}
	st.AuthURL = s.AuthURL
	if s.Self != nil {
		for _, ip := range s.Self.TailscaleIPs {
			if strings.Count(ip, ".") == 3 {
				st.IP = ip
				break
			}
		}
		st.Name = strings.TrimSuffix(s.Self.DNSName, ".")
		for id, u := range s.User {
			if id == jsonID(s.Self.UserID) {
				st.Account = u.LoginName
			}
		}
	}
	if st.State == "login" && st.AuthURL == "" && upRunning {
		st.State = "starting"
	}
	if st.State != "running" && upErr != "" && !upRunning {
		st.Error = upErr
	}
	return st
}

func jsonID(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func tailscaleUp() {
	tsUp.Lock()
	if tsUp.running {
		tsUp.Unlock()
		return
	}
	tsUp.running = true
	tsUp.err = ""
	tsUp.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		out, err := exec.CommandContext(ctx, tailscaleBin(), "up", "--reset", "--hostname", Hostname()).CombinedOutput()
		tsUp.Lock()
		tsUp.running = false
		if err != nil {
			msg := strings.TrimSpace(string(out))
			if i := strings.LastIndex(msg, "\n"); i >= 0 {
				msg = msg[i+1:]
			}
			if msg == "" {
				msg = err.Error()
			}
			tsUp.err = "Tailscale could not connect: " + msg
			log.Printf("tailscale up: %v: %s", err, strings.TrimSpace(string(out)))
		}
		tsUp.Unlock()
	}()
}

func SetTailscale(ctx context.Context, on bool) error {
	if err := needRoot(); err != nil {
		return err
	}
	if !unitExists(TailscaleUnit) || tailscaleBin() == "" {
		return &Error{Msg: "Tailscale is not installed on this server. Reinstall it from a newer BlockHost OS ISO."}
	}
	if !on {
		run(ctx, tailscaleBin(), "down")
		_, err := run(ctx, "systemctl", "disable", "--now", TailscaleUnit+".service")
		return err
	}
	if _, err := run(ctx, "systemctl", "enable", "--now", TailscaleUnit+".service"); err != nil {
		return err
	}
	for i := 0; i < 40 && TailscaleStatus(ctx).State == "starting"; i++ {
		time.Sleep(250 * time.Millisecond)
	}
	tailscaleUp()
	return nil
}

func TailscaleLogout(ctx context.Context) error {
	if err := needRoot(); err != nil {
		return err
	}
	if !ServiceState(ctx, TailscaleUnit).Enabled {
		return &Error{Msg: "Tailscale is off"}
	}
	if _, err := run(ctx, tailscaleBin(), "logout"); err != nil {
		return err
	}
	tailscaleUp()
	return nil
}
