package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const DefaultServer = "https://ntfy.sh"

const (
	Crash     = "crash"
	State     = "state"
	Backup    = "backup"
	Resources = "resources"
	Update    = "update"
	Join      = "join"
)

type Kind struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Help  string `json:"help"`
	On    bool   `json:"on"`
	prio  int
	quiet time.Duration
}

var kinds = []Kind{
	{ID: Crash, Name: "Server crashed", Help: "A Minecraft server stopped by itself or could not start.", On: true, prio: 5},
	{ID: State, Name: "Server started or stopped", Help: "A Minecraft server is ready for players, or was stopped.", On: true, prio: 3},
	{ID: Backup, Name: "Backup failed", Help: "A backup could not be made or copied to its second location.", On: true, prio: 4},
	{ID: Resources, Name: "Disk or memory nearly full", Help: "The disk is over 90% full, or memory has been over 95% for five minutes.", On: true, prio: 4},
	{ID: Update, Name: "BlockHost update available", Help: "A new version of BlockHost can be installed.", On: true, prio: 2},
	{ID: Join, Name: "Player joined", Help: "Someone joined a server. At most one alert per player every 10 minutes.", On: false, prio: 3, quiet: 10 * time.Minute},
}

func kind(id string) (Kind, bool) {
	for _, k := range kinds {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

type Status struct {
	Enabled bool       `json:"enabled"`
	Server  string     `json:"server"`
	Topic   string     `json:"topic"`
	Kinds   []Kind     `json:"kinds"`
	Sent    *time.Time `json:"sent,omitempty"`
	Error   string     `json:"error,omitempty"`
}

type Change struct {
	Enabled  *bool           `json:"enabled"`
	Server   *string         `json:"server"`
	Kinds    map[string]bool `json:"kinds"`
	NewTopic bool            `json:"newTopic"`
}

type config struct {
	Enabled bool            `json:"enabled"`
	Server  string          `json:"server,omitempty"`
	Topic   string          `json:"topic,omitempty"`
	Kinds   map[string]bool `json:"kinds,omitempty"`
	Update  string          `json:"update,omitempty"`
}

type Alert struct {
	Kind   string
	Server string
	Title  string
	Text   string
}

type message struct {
	Topic    string `json:"topic"`
	Title    string `json:"title"`
	Message  string `json:"message"`
	Priority int    `json:"priority"`
	Click    string `json:"click,omitempty"`
	server   string
}

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

type Service struct {
	mu     sync.Mutex
	path   string
	cfg    config
	sent   time.Time
	err    string
	recent map[string]time.Time
	queue  chan message
	Host   string
	Client *http.Client
	Waits  []time.Duration
}

func New(dataDir string) *Service {
	s := &Service{
		path:   filepath.Join(dataDir, "notify.json"),
		recent: map[string]time.Time{},
		queue:  make(chan message, 64),
		Client: &http.Client{Timeout: 20 * time.Second},
		Waits:  []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute},
	}
	if b, err := os.ReadFile(s.path); err == nil {
		if err := json.Unmarshal(b, &s.cfg); err != nil {
			log.Printf("alerts: could not read %s: %v", s.path, err)
		}
	}
	return s
}

func newTopic() string {
	b := make([]byte, 16)
	rand.Read(b)
	return "blockhost-" + hex.EncodeToString(b)
}

func (c config) server() string {
	if c.Server == "" {
		return DefaultServer
	}
	return c.Server
}

func (c config) on(k Kind) bool {
	if v, ok := c.Kinds[k.ID]; ok {
		return v
	}
	return k.On
}

func (s *Service) save(c config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.cfg = c
	return nil
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Enabled: s.cfg.Enabled, Server: s.cfg.server(), Topic: s.cfg.Topic, Error: s.err}
	for _, k := range kinds {
		k.On = s.cfg.on(k)
		st.Kinds = append(st.Kinds, k)
	}
	if !s.sent.IsZero() {
		t := s.sent
		st.Sent = &t
	}
	return st
}

func cleanServer(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", &ValidationError{"enter the ntfy server as a web address, for example https://ntfy.sh"}
	}
	v = strings.TrimRight(v, "/")
	if v == DefaultServer {
		return "", nil
	}
	return v, nil
}

func (s *Service) Set(ch Change) (Status, error) {
	s.mu.Lock()
	c := s.cfg
	c.Kinds = map[string]bool{}
	for k, v := range s.cfg.Kinds {
		c.Kinds[k] = v
	}
	for id, v := range ch.Kinds {
		if _, ok := kind(id); !ok {
			s.mu.Unlock()
			return Status{}, &ValidationError{"unknown alert type " + id}
		}
		c.Kinds[id] = v
	}
	if ch.Server != nil {
		v, err := cleanServer(*ch.Server)
		if err != nil {
			s.mu.Unlock()
			return Status{}, err
		}
		c.Server = v
	}
	if ch.Enabled != nil {
		c.Enabled = *ch.Enabled
	}
	if ch.NewTopic || (c.Enabled && c.Topic == "") {
		c.Topic = newTopic()
	}
	err := s.save(c)
	if err == nil {
		s.err = ""
	}
	s.mu.Unlock()
	if err != nil {
		return Status{}, err
	}
	return s.Status(), nil
}

func (s *Service) link(server string) string {
	q := ""
	if s.Host != "" {
		q = "?host=" + url.QueryEscape(s.Host)
	}
	if server == "" {
		return "blockhost://open" + q
	}
	return "blockhost://server/" + url.PathEscape(server) + q
}

func (s *Service) Send(a Alert) {
	k, ok := kind(a.Kind)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.cfg.Enabled || s.cfg.Topic == "" || !s.cfg.on(k) {
		return
	}
	now := time.Now()
	quiet := max(k.quiet, 30*time.Second)
	key := a.Kind + "\x00" + a.Server + "\x00" + a.Title + "\x00" + a.Text
	if t, ok := s.recent[key]; ok && now.Sub(t) < quiet {
		return
	}
	for r, t := range s.recent {
		if now.Sub(t) > time.Hour {
			delete(s.recent, r)
		}
	}
	s.recent[key] = now
	m := message{Topic: s.cfg.Topic, Title: a.Title, Message: a.Text, Priority: k.prio, Click: s.link(a.Server), server: s.cfg.server()}
	select {
	case s.queue <- m:
	default:
		s.err = "Too many alerts are waiting to be sent, so some were dropped."
	}
}

func (s *Service) NewVersion(v string) {
	s.mu.Lock()
	if s.cfg.Update == v || !s.cfg.Enabled {
		s.mu.Unlock()
		return
	}
	c := s.cfg
	c.Update = v
	if err := s.save(c); err != nil {
		log.Printf("alerts: %v", err)
	}
	s.mu.Unlock()
	s.Send(Alert{Kind: Update, Title: "BlockHost " + v + " is available", Text: "Install it in Settings > Updates."})
}

func (s *Service) Test(ctx context.Context, name string) (Status, error) {
	s.mu.Lock()
	c := s.cfg
	m := message{Topic: c.Topic, Title: "Test alert from " + name, Message: "Alerts from BlockHost reach this device.", Priority: 4, Click: s.link(""), server: c.server()}
	s.mu.Unlock()
	if !c.Enabled || c.Topic == "" {
		return Status{}, &ValidationError{"turn on alerts first"}
	}
	_, err := s.post(ctx, m)
	s.result(err)
	if err != nil {
		return Status{}, err
	}
	return s.Status(), nil
}

func (s *Service) result(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.err = err.Error()
		return
	}
	s.err = ""
	s.sent = time.Now()
}

func (s *Service) post(ctx context.Context, m message) (retry bool, err error) {
	b, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.server, bytes.NewReader(b))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "BlockHost")
	resp, err := s.Client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return true, fmt.Errorf("Could not reach %s: %w", m.server, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return true, fmt.Errorf("%s is limiting how many alerts this server can send", m.server)
	case resp.StatusCode >= 500:
		return true, fmt.Errorf("%s answered HTTP %d", m.server, resp.StatusCode)
	case resp.StatusCode >= 300:
		return false, fmt.Errorf("%s refused the alert (HTTP %d)", m.server, resp.StatusCode)
	}
	return false, nil
}

func (s *Service) Run(ctx context.Context) {
	for {
		var m message
		select {
		case <-ctx.Done():
			return
		case m = <-s.queue:
		}
		for i := 0; ; i++ {
			retry, err := s.post(ctx, m)
			if ctx.Err() != nil {
				return
			}
			s.result(err)
			if err == nil || !retry || i >= len(s.Waits) {
				if err != nil {
					log.Printf("alerts: %v", err)
				}
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.Waits[i]):
			}
		}
	}
}

type Usage struct {
	Disk float64
	Mem  float64
}

type level struct {
	high, low float64
	need      int
	count     int
	raised    bool
}

func (l *level) step(v float64) bool {
	if v < l.low {
		l.raised = false
	}
	if v < l.high {
		l.count = 0
		return false
	}
	l.count++
	if l.raised || l.count < l.need {
		return false
	}
	l.raised = true
	return true
}

func (s *Service) Watch(ctx context.Context, every time.Duration, usage func() (Usage, bool)) {
	disk := level{high: 90, low: 85, need: 1}
	mem := level{high: 95, low: 88, need: 5}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.mu.Lock()
		on := s.cfg.Enabled
		s.mu.Unlock()
		if !on {
			continue
		}
		u, ok := usage()
		if !ok {
			continue
		}
		if disk.step(u.Disk) {
			s.Send(Alert{Kind: Resources, Title: "Disk nearly full", Text: fmt.Sprintf("The disk is %.0f%% full. Delete old backups or files before servers run out of space.", u.Disk)})
		}
		if mem.step(u.Mem) {
			s.Send(Alert{Kind: Resources, Title: "Memory nearly full", Text: fmt.Sprintf("Memory has been above 95%% for a while (now %.0f%%). Servers may slow down or be stopped.", u.Mem)})
		}
	}
}
