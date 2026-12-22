package servers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"blockhost/daemon/internal/java"
	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/runtimes"
	"blockhost/daemon/internal/store"
)

type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func badRequest(format string, a ...any) error { return &Error{400, fmt.Sprintf(format, a...)} }
func conflict(format string, a ...any) error   { return &Error{409, fmt.Sprintf(format, a...)} }

var ErrNotFound = &Error{404, "server not found"}

type Manager struct {
	PublicName  func() string
	AfterBackup func(ctx context.Context, id, name, file string, log func(string)) error
	OnEvent     func(kind, id, name, detail string)
	ctx         context.Context
	dataDir     string
	store       *store.Store
	java        *java.Manager
	providers   map[string]runtimes.Provider
	totalMem    uint64
	jobs        *jobs.Jobs
	active      func() bool
	launcher    launcher

	fwMu      sync.Mutex
	portMu    sync.Mutex
	mu        sync.RWMutex
	instances map[string]*Instance
	public    *publicState
}

type CreateRequest struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Version string `json:"version"`
	RAMMB   int    `json:"ramMB"`
	Port    int    `json:"port"`
	EULA    bool   `json:"eula"`
}

func NewManager(ctx context.Context, dataDir string, st *store.Store, jm *java.Manager, providers map[string]runtimes.Provider, totalMem uint64, jb *jobs.Jobs, active func() bool) (*Manager, error) {
	m := &Manager{
		jobs:      jb,
		active:    active,
		ctx:       ctx,
		dataDir:   dataDir,
		store:     st,
		java:      jm,
		providers: providers,
		totalMem:  totalMem,
		instances: map[string]*Instance{},
		public:    newPublicState(),
	}
	l, err := newLauncher(dataDir)
	if err != nil {
		return nil, err
	}
	m.launcher = l
	if err := os.MkdirAll(m.serversDir(), 0o755); err != nil {
		return nil, err
	}
	cfgs, err := st.Servers()
	if err != nil {
		return nil, err
	}
	for _, cfg := range cfgs {
		in := newInstance(m, cfg, m.serverDir(cfg.ID))
		if !cfg.Installed {
			in.state = StateInstallFailed
			in.lastError = "Installation did not finish"
		} else {
			m.reattach(in)
		}
		m.instances[cfg.ID] = in
	}
	if err := m.syncFirewall(); err != nil {
		log.Printf("%s", err)
	}
	go m.runPublic(ctx)
	m.requestPublicSync()
	return m, nil
}

func (m *Manager) serversDir() string         { return filepath.Join(m.dataDir, "servers") }
func (m *Manager) serverDir(id string) string { return filepath.Join(m.serversDir(), id) }

func (m *Manager) Providers() map[string]runtimes.Provider { return m.providers }

func (m *Manager) get(id string) (*Instance, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	in, ok := m.instances[id]
	if !ok {
		return nil, ErrNotFound
	}
	return in, nil
}

func (m *Manager) all() []*Instance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Instance, 0, len(m.instances))
	for _, in := range m.instances {
		out = append(out, in)
	}
	return out
}

func (m *Manager) List() []View {
	out := []View{}
	for _, in := range m.all() {
		out = append(out, in.View())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (m *Manager) Get(id string) (View, error) {
	in, err := m.get(id)
	if err != nil {
		return View{}, err
	}
	return in.View(), nil
}

func (m *Manager) Dir(id string) (string, error) {
	in, err := m.get(id)
	if err != nil {
		return "", err
	}
	return in.dir, nil
}

func (m *Manager) Console(id string) (*Console, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	return in.console, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func portFree(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func freeRconPort(used map[int]bool, gamePort int) int {
	for p := 25575; p < 65535; p++ {
		if p != gamePort && !used[p] && portFree(p) {
			return p
		}
	}
	return 0
}

func (m *Manager) ensureRconPort(in *Instance) error {
	m.portMu.Lock()
	defer m.portMu.Unlock()
	used := map[int]bool{}
	for _, o := range m.all() {
		if o == in {
			continue
		}
		oc := o.Config()
		used[oc.Port] = true
		used[oc.RconPort] = true
	}
	cfg := in.Config()
	old := cfg.RconPort
	if old < 1024 || old == cfg.Port || used[old] || !portFree(old) {
		p := freeRconPort(used, cfg.Port)
		if p == 0 {
			return conflict("no free port for RCON")
		}
		in.mu.Lock()
		in.cfg.RconPort = p
		cfg = in.cfg
		in.mu.Unlock()
		if err := m.store.SaveServer(cfg); err != nil {
			return err
		}
		in.logf("RCON port %d is taken, using %d instead", old, p)
	}
	return m.syncFirewall()
}

func (m *Manager) UsedPorts() map[int]bool {
	return m.usedPorts()
}

func (m *Manager) usedPorts() map[int]bool {
	used := map[int]bool{}
	for _, in := range m.all() {
		cfg := in.Config()
		used[cfg.Port] = true
		used[cfg.RconPort] = true
	}
	return used
}

func (m *Manager) Create(req CreateRequest) (View, error) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 48 {
		return View{}, badRequest("name must be 1 to 48 characters")
	}
	if _, ok := m.providers[req.Type]; !ok {
		return View{}, badRequest("unknown server type %q", req.Type)
	}
	if strings.TrimSpace(req.Version) == "" {
		return View{}, badRequest("version is required")
	}
	if !req.EULA {
		return View{}, badRequest("you must accept the Minecraft EULA")
	}
	maxRAM := int(m.totalMem / (1 << 20))
	if req.RAMMB < 512 || (maxRAM > 0 && req.RAMMB > maxRAM) {
		return View{}, badRequest("RAM must be between 512 MB and %d MB", maxRAM)
	}
	if req.Port < 1024 || req.Port > 65535 {
		return View{}, badRequest("port must be between 1024 and 65535")
	}
	m.portMu.Lock()
	defer m.portMu.Unlock()
	used := m.usedPorts()
	if used[req.Port] {
		return View{}, conflict("port %d is already used by another server", req.Port)
	}
	if !portFree(req.Port) {
		return View{}, conflict("port %d is in use by another program", req.Port)
	}
	rconPort := freeRconPort(used, req.Port)
	if rconPort == 0 {
		return View{}, conflict("no free port for RCON")
	}
	cfg := store.Server{
		ID:           randomHex(4),
		Name:         req.Name,
		Type:         req.Type,
		Version:      strings.TrimSpace(req.Version),
		RAMMB:        req.RAMMB,
		Port:         req.Port,
		RconPort:     rconPort,
		RconPassword: randomHex(16),
		CreatedAt:    time.Now().UTC(),
	}
	if err := os.MkdirAll(m.serverDir(cfg.ID), 0o755); err != nil {
		return View{}, err
	}
	if err := m.store.SaveServer(cfg); err != nil {
		return View{}, err
	}
	in := newInstance(m, cfg, m.serverDir(cfg.ID))
	in.state = StateInstalling
	m.mu.Lock()
	m.instances[cfg.ID] = in
	m.mu.Unlock()
	if err := m.syncFirewall(); err != nil {
		log.Printf("%s", err)
	}
	go m.install(in)
	return in.View(), nil
}

func (m *Manager) Install(id string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.state != StateInstallFailed {
		return conflict("server is %s", in.state)
	}
	in.setState(StateInstalling)
	go m.install(in)
	return nil
}

func (m *Manager) install(in *Instance) {
	log := func(s string) { in.console.Line("[BlockHost] " + s) }
	err := m.doInstall(in, log)
	in.mu.Lock()
	defer in.mu.Unlock()
	if err != nil {
		in.lastError = err.Error()
		log("Install failed: " + err.Error())
		in.setState(StateInstallFailed)
		return
	}
	in.lastError = ""
	log("Install complete. Press Start to launch the server.")
	in.setState(StateStopped)
}

func (m *Manager) doInstall(in *Instance, log func(string)) error {
	cfg := in.Config()
	prov := m.providers[cfg.Type]
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Minute)
	defer cancel()
	log(fmt.Sprintf("Resolving %s %s...", cfg.Type, cfg.Version))
	art, err := prov.Resolve(ctx, cfg.Version)
	if err != nil {
		return err
	}
	if _, err := m.java.Ensure(ctx, art.JavaMajor, log); err != nil {
		return err
	}
	log("Downloading server jar...")
	jar := filepath.Join(in.dir, "server.jar")
	err = runtimes.Download(ctx, art.URL, jar, art, func(done, total int64) {
		if total > 0 {
			log(fmt.Sprintf("  %d%% (%.1f / %.1f MB)", done*100/total, float64(done)/1e6, float64(total)/1e6))
		}
	})
	if err != nil {
		return err
	}
	eula := "#Accepted through BlockHost on " + time.Now().UTC().Format(time.RFC3339) + "\neula=true\n"
	if err := os.WriteFile(filepath.Join(in.dir, "eula.txt"), []byte(eula), 0o644); err != nil {
		return err
	}
	cfg.JavaMajor = art.JavaMajor
	cfg.Installed = true
	if err := writeProperties(in.dir, cfg); err != nil {
		return err
	}
	if err := m.store.SaveServer(cfg); err != nil {
		return err
	}
	in.mu.Lock()
	in.cfg = cfg
	in.mu.Unlock()
	return nil
}

func writeProperties(dir string, cfg store.Server) error {
	return updateProperties(filepath.Join(dir, "server.properties"),
		map[string]string{
			"server-port":           strconv.Itoa(cfg.Port),
			"enable-rcon":           "true",
			"rcon.port":             strconv.Itoa(cfg.RconPort),
			"rcon.password":         cfg.RconPassword,
			"broadcast-rcon-to-ops": "false",
		},
		map[string]string{
			"motd":                escapeProp(cfg.Name),
			"view-distance":       "8",
			"simulation-distance": "6",
		})
}

func (m *Manager) Start(id string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	return m.startLocked(in)
}

func (m *Manager) startLocked(in *Instance) error {
	switch in.state {
	case StateStopped, StateCrashed:
	default:
		return conflict("server is %s", in.state)
	}
	if in.task == "restore" {
		return conflict("a backup is being restored")
	}
	if err := in.checkWorld(); err != nil {
		in.lastError = err.Error()
		return badRequest("%s", err)
	}
	in.stopReq = false
	in.lastError = ""
	in.gen++
	in.setState(StateStarting)
	go m.launch(in, in.gen)
	return nil
}

func (m *Manager) Stop(id string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	in.restartPending = false
	return in.stopLocked()
}

func (m *Manager) Kill(id string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	in.mu.Lock()
	exited := in.exited
	live := in.link != nil
	err = in.killLocked()
	in.mu.Unlock()
	if err != nil || !live || exited == nil {
		return err
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
	}
	return nil
}

func (m *Manager) Restart(id string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	switch in.state {
	case StateStopped, StateCrashed:
		return m.startLocked(in)
	case StateStarting, StateRunning:
	default:
		return conflict("server is %s", in.state)
	}
	exited := in.exited
	if err := in.stopLocked(); err != nil {
		return err
	}
	if exited == nil {
		return m.startLocked(in)
	}
	in.restartPending = true
	go func() {
		<-exited
		in.mu.Lock()
		defer in.mu.Unlock()
		if in.state == StateStopped && in.restartPending {
			in.restartPending = false
			m.startLocked(in)
		}
	}()
	return nil
}

func (m *Manager) Command(id, cmd string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	return in.command(cmd)
}

func (m *Manager) Delete(id string, deleteBackups bool) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	in.mu.Lock()
	switch in.state {
	case StateStopped, StateCrashed, StateInstallFailed:
	default:
		in.mu.Unlock()
		return conflict("stop the server before deleting it")
	}
	if in.task != "" {
		in.mu.Unlock()
		return conflict("wait for the %s to finish", in.task)
	}
	in.setState(StateDeleted)
	in.mu.Unlock()
	m.mu.Lock()
	delete(m.instances, id)
	m.mu.Unlock()
	if err := m.store.DeleteServer(id); err != nil {
		return err
	}
	if err := m.syncFirewall(); err != nil {
		log.Printf("%s", err)
	}
	m.requestPublicSync()
	if deleteBackups {
		os.RemoveAll(m.backupDir(id))
	}
	return os.RemoveAll(in.dir)
}

func (m *Manager) Samples() []store.ServerSample {
	now := time.Now().Unix()
	var out []store.ServerSample
	for _, in := range m.all() {
		in.mu.Lock()
		if in.state == StateRunning || in.state == StateStarting {
			out = append(out, store.ServerSample{TS: now, ServerID: in.cfg.ID, CPU: in.cpu, Mem: in.mem, Players: in.playerCount, TPS: in.tps})
		}
		in.mu.Unlock()
	}
	return out
}

func (m *Manager) Run(ctx context.Context) {
	go m.runScheduler(ctx)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var last time.Time
	wasActive := true
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		active := m.active()
		if active && time.Since(last) < 5*time.Second {
			continue
		}
		if !active && !wasActive {
			continue
		}
		wasActive = active
		last = time.Now()
		var wg sync.WaitGroup
		for _, in := range m.all() {
			wg.Add(1)
			go func(in *Instance) {
				defer wg.Done()
				in.poll(active)
			}(in)
		}
		wg.Wait()
	}
}

func (m *Manager) Mode() string { return m.launcher.mode() }

func (m *Manager) Owner() (int, int) { return m.launcher.owner() }

func (m *Manager) Shutdown(timeout time.Duration) {
	if m.launcher.keepOnShutdown() {
		for _, in := range m.all() {
			in.mu.Lock()
			in.detached = true
			if in.link != nil {
				in.link.conn.Close()
			}
			in.mu.Unlock()
		}
		return
	}
	m.StopAll(timeout)
}

func (m *Manager) StopAll(timeout time.Duration) {
	var waits []chan struct{}
	for _, in := range m.all() {
		in.mu.Lock()
		if in.state == StateStarting || in.state == StateRunning {
			if in.exited != nil {
				waits = append(waits, in.exited)
			}
			in.stopLocked()
		}
		in.mu.Unlock()
	}
	deadline := time.After(timeout)
	for _, w := range waits {
		select {
		case <-w:
		case <-deadline:
			for _, in := range m.all() {
				in.mu.Lock()
				in.killLocked()
				in.mu.Unlock()
			}
			return
		}
	}
}
