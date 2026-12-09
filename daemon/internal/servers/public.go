package servers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"blockhost/daemon/internal/upnp"
)

type PublicStatus struct {
	Enabled    bool       `json:"enabled"`
	State      string     `json:"state"`
	Port       int        `json:"port"`
	LocalIP    string     `json:"localIP"`
	ExternalIP string     `json:"externalIP"`
	Hostname   string     `json:"hostname,omitempty"`
	Bedrock    int        `json:"bedrock,omitempty"`
	BedrockOK  bool       `json:"bedrockOK,omitempty"`
	Shared     bool       `json:"shared"`
	Error      string     `json:"error,omitempty"`
	Checked    *time.Time `json:"checked,omitempty"`
}

type publicState struct {
	mu        sync.Mutex
	cond      *sync.Cond
	requested int
	completed int
	kick      chan struct{}
	status    map[string]PublicStatus
	mapped    map[string]int
}

const publicLease = 3600

func newPublicState() *publicState {
	p := &publicState{kick: make(chan struct{}, 1), status: map[string]PublicStatus{}, mapped: map[string]int{}}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (m *Manager) requestPublicSync() int {
	p := m.public
	p.mu.Lock()
	p.requested++
	n := p.requested
	p.mu.Unlock()
	select {
	case p.kick <- struct{}{}:
	default:
	}
	return n
}

func (m *Manager) waitPublicSync(n int, timeout time.Duration) {
	p := m.public
	done := make(chan struct{})
	go func() {
		p.mu.Lock()
		for p.completed < n {
			p.cond.Wait()
		}
		p.mu.Unlock()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}

func (m *Manager) runPublic(ctx context.Context) {
	t := time.NewTicker(20 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.public.kick:
		case <-t.C:
		}
		p := m.public
		p.mu.Lock()
		target := p.requested
		p.mu.Unlock()
		m.syncPublic(ctx)
		p.mu.Lock()
		if target > p.completed {
			p.completed = target
		}
		p.cond.Broadcast()
		p.mu.Unlock()
	}
}

func defaultLocalIP() string {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func (m *Manager) syncPublic(ctx context.Context) {
	want := map[string]int{}
	names := map[string]string{}
	udp := map[string]int{}
	for _, in := range m.all() {
		cfg := in.Config()
		if cfg.Public {
			want[cfg.ID] = cfg.Port
			names[cfg.ID] = cfg.Name
			if cfg.Crossplay && cfg.BedrockPort > 0 {
				udp[cfg.ID+udpSuffix] = cfg.BedrockPort
			}
		}
	}
	p := m.public
	p.mu.Lock()
	mapped := map[string]int{}
	for k, v := range p.mapped {
		mapped[k] = v
	}
	p.mu.Unlock()
	if len(want) == 0 && len(mapped) == 0 {
		p.mu.Lock()
		p.status = map[string]PublicStatus{}
		p.mu.Unlock()
		return
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	gw, gwErr := upnp.Discover(dctx, 3*time.Second)
	for id, port := range mapped {
		proto := "TCP"
		if strings.HasSuffix(id, udpSuffix) {
			proto = "UDP"
			if udp[id] == port {
				continue
			}
		} else if want[id] == port {
			continue
		}
		if gw != nil {
			if err := gw.DeletePortMapping(dctx, port, proto); err != nil {
				log.Printf("upnp: could not close %s port %d: %v", proto, port, err)
			}
		}
		delete(mapped, id)
	}
	ext := ""
	var extErr error
	if gw != nil {
		ext, extErr = gw.ExternalIP(dctx)
	}
	now := time.Now()
	status := map[string]PublicStatus{}
	for id, port := range want {
		st := PublicStatus{Enabled: true, Port: port, Checked: &now, ExternalIP: ext}
		if ext != "" {
			st.Shared = upnp.Shared(ext)
		}
		if gw == nil {
			st.State = "failed"
			st.LocalIP = defaultLocalIP()
			st.Error = "Your router did not answer UPnP requests. UPnP may be turned off in its settings."
			if gwErr != nil && !errors.Is(gwErr, upnp.ErrNoGateway) {
				st.Error = "Could not reach your router: " + gwErr.Error()
			}
			status[id] = st
			delete(mapped, id)
			continue
		}
		st.LocalIP = gw.LocalIP
		desc := "BlockHost " + names[id]
		err := gw.AddPortMapping(dctx, port, "TCP", desc, publicLease)
		var f *upnp.Fault
		if errors.As(err, &f) && f.Code == 725 {
			err = gw.AddPortMapping(dctx, port, "TCP", desc, 0)
		}
		if err != nil {
			delete(mapped, id)
			st.State = "failed"
			st.Error = "Your router did not open the port: " + err.Error() + "."
			if ex, lerr := gw.PortMapping(dctx, port, "TCP"); lerr == nil {
				switch {
				case ex.Client == gw.LocalIP && ex.Port == port && ex.Enabled:
					st.State = "open"
					st.Error = "Your router already forwards this port to this server, so BlockHost left that rule as it is."
				case ex.Client == gw.LocalIP && ex.Port == port:
					st.Error = fmt.Sprintf("Your router has a rule for port %d pointing to this server, but it is turned off. Turn it on in your router's settings.", port)
				default:
					st.Error = fmt.Sprintf("Your router already forwards port %d to another device (%s:%d). Change that rule to point to %s, or give this server a different port.", port, ex.Client, ex.Port, gw.LocalIP)
				}
			} else {
				st.Error += fmt.Sprintf(" If you have already forwarded port %d to %s in your router's settings, players can already join and you can turn this off.", port, gw.LocalIP)
			}
		} else {
			st.State = "open"
			if extErr != nil {
				st.Error = "The port is open, but your router did not report its internet address."
			}
			if mapped[id] != port {
				log.Printf("upnp: opened TCP port %d for %s", port, names[id])
			}
			mapped[id] = port
		}
		status[id] = st
	}
	for key, port := range udp {
		id := strings.TrimSuffix(key, udpSuffix)
		st, ok := status[id]
		if !ok {
			continue
		}
		st.Bedrock = port
		if gw != nil && st.State == "open" {
			desc := "BlockHost " + names[id] + " Bedrock"
			err := gw.AddPortMapping(dctx, port, "UDP", desc, publicLease)
			var f *upnp.Fault
			if errors.As(err, &f) && f.Code == 725 {
				err = gw.AddPortMapping(dctx, port, "UDP", desc, 0)
			}
			if err == nil {
				st.BedrockOK = true
				mapped[key] = port
			} else {
				delete(mapped, key)
				if ex, lerr := gw.PortMapping(dctx, port, "UDP"); lerr == nil && ex.Client == gw.LocalIP && ex.Enabled {
					st.BedrockOK = true
				}
			}
		}
		status[id] = st
	}
	p.mu.Lock()
	p.mapped = mapped
	p.status = status
	p.mu.Unlock()
}

const udpSuffix = "#udp"

func (m *Manager) Public(id string) (PublicStatus, error) {
	in, err := m.get(id)
	if err != nil {
		return PublicStatus{}, err
	}
	cfg := in.Config()
	m.public.mu.Lock()
	st, ok := m.public.status[id]
	m.public.mu.Unlock()
	if !cfg.Public {
		st := PublicStatus{State: "off", Port: cfg.Port, LocalIP: defaultLocalIP()}
		if m.PublicName != nil {
			st.Hostname = m.PublicName()
		}
		return st, nil
	}
	if !ok || st.Port != cfg.Port {
		return PublicStatus{Enabled: true, State: "working", Port: cfg.Port, LocalIP: defaultLocalIP()}, nil
	}
	if m.PublicName != nil {
		st.Hostname = m.PublicName()
	}
	return st, nil
}

func (m *Manager) SetPublic(id string, on bool) (PublicStatus, error) {
	in, err := m.get(id)
	if err != nil {
		return PublicStatus{}, err
	}
	in.mu.Lock()
	in.cfg.Public = on
	cfg := in.cfg
	in.mu.Unlock()
	if err := m.store.SaveServer(cfg); err != nil {
		return PublicStatus{}, err
	}
	m.waitPublicSync(m.requestPublicSync(), 20*time.Second)
	return m.Public(id)
}

func (m *Manager) RecheckPublic(id string) (PublicStatus, error) {
	if _, err := m.get(id); err != nil {
		return PublicStatus{}, err
	}
	m.waitPublicSync(m.requestPublicSync(), 20*time.Second)
	return m.Public(id)
}
