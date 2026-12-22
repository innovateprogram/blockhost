package servers

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	"blockhost/daemon/internal/mcrun"
	"blockhost/daemon/internal/rcon"
	"blockhost/daemon/internal/store"
)

type State string

const (
	StateInstalling    State = "installing"
	StateInstallFailed State = "install_failed"
	StateStopped       State = "stopped"
	StateStarting      State = "starting"
	StateRunning       State = "running"
	StateStopping      State = "stopping"
	StateCrashed       State = "crashed"
	StateDeleted       State = "deleted"
)

type Instance struct {
	crossplayPending bool
	mu               sync.Mutex
	cfg              store.Server
	dir              string
	state            State
	lastError        string
	console          *Console
	gen              int

	m        *Manager
	link     *link
	detached bool

	worldExisted bool
	runnerPid    int
	exited       chan struct{}
	stopReq      bool
	startedAt    time.Time
	proc         *process.Process

	cpu         float64
	mem         uint64
	players     []string
	playerCount int
	maxPlayers  int
	tps         *float64

	rcon     *rcon.Client
	tpsMode  string
	lastRcon time.Time

	task           string
	restartPending bool
}

type View struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	Version     string     `json:"version"`
	RAMMB       int        `json:"ramMB"`
	Port        int        `json:"port"`
	JavaMajor   int        `json:"javaMajor"`
	State       State      `json:"state"`
	Error       string     `json:"error,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	CPU         float64    `json:"cpu"`
	Mem         uint64     `json:"mem"`
	Players     []string   `json:"players"`
	PlayerCount int        `json:"playerCount"`
	MaxPlayers  int        `json:"maxPlayers"`
	TPS         *float64   `json:"tps"`
	Task        string     `json:"task,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	Public      bool       `json:"public"`
	Crossplay   bool       `json:"crossplay"`
	BedrockPort int        `json:"bedrockPort,omitempty"`
}

func newInstance(m *Manager, cfg store.Server, dir string) *Instance {
	return &Instance{m: m, cfg: cfg, dir: dir, state: StateStopped, console: newConsole()}
}

func (in *Instance) Config() store.Server {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.cfg
}

func (in *Instance) View() View {
	in.mu.Lock()
	defer in.mu.Unlock()
	v := View{
		ID:          in.cfg.ID,
		Name:        in.cfg.Name,
		Type:        in.cfg.Type,
		Version:     in.cfg.Version,
		RAMMB:       in.cfg.RAMMB,
		Port:        in.cfg.Port,
		JavaMajor:   in.cfg.JavaMajor,
		State:       in.state,
		Error:       in.lastError,
		CPU:         in.cpu,
		Mem:         in.mem,
		Players:     append([]string{}, in.players...),
		PlayerCount: in.playerCount,
		MaxPlayers:  in.maxPlayers,
		TPS:         in.tps,
		Task:        in.task,
		CreatedAt:   in.cfg.CreatedAt,
		Public:      in.cfg.Public,
		Crossplay:   in.cfg.Crossplay,
		BedrockPort: in.cfg.BedrockPort,
	}
	if in.link != nil {
		t := in.startedAt
		v.StartedAt = &t
	}
	return v
}

func (in *Instance) setState(s State) {
	in.state = s
	if s != StateRunning && s != StateStarting {
		in.cpu, in.mem = 0, 0
		in.players, in.playerCount, in.maxPlayers, in.tps = nil, 0, 0, nil
	}
	in.console.Emit(Event{Type: "state", Data: string(s)})
}

func (in *Instance) logf(format string, a ...any) {
	in.console.Line("[BlockHost] " + fmt.Sprintf(format, a...))
}

type link struct {
	mu   sync.Mutex
	conn net.Conn
	enc  *json.Encoder
}

func (l *link) send(cmd string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return l.enc.Encode(mcrun.Msg{Type: "cmd", Data: cmd})
}

func (m *Manager) launch(in *Instance, gen int) {
	in.mu.Lock()
	major := in.cfg.JavaMajor
	in.mu.Unlock()

	err := m.ensureRconPort(in)
	var bin string
	if err == nil {
		bin, err = m.java.Ensure(m.ctx, major, func(s string) { in.logf("%s", s) })
	}
	if err == nil {
		in.fixPlayerUUIDs(m.ctx)
	}

	in.mu.Lock()
	if in.gen != gen || in.state != StateStarting || in.link != nil {
		in.mu.Unlock()
		return
	}
	fail := func(err error) {
		in.lastError = err.Error()
		in.logf("Could not start: %s", err)
		in.setState(StateCrashed)
		in.emit(EventCrashed, in.lastError)
	}
	if err != nil {
		fail(err)
		in.mu.Unlock()
		return
	}
	if err := writeProperties(in.dir, in.cfg); err != nil {
		fail(err)
		in.mu.Unlock()
		return
	}
	m.prepareCrossplay(in)
	if err := in.checkWorld(); err != nil {
		fail(err)
		in.mu.Unlock()
		return
	}
	in.worldExisted = in.worldIsDir()
	if warn := m.ramWarning(in.cfg.RAMMB); warn != "" {
		in.logf("Warning: %s", warn)
	}
	args := append(jvmArgs(in.cfg.RAMMB, major), "-jar", "server.jar", "nogui")
	id := in.cfg.ID
	spec := mcrun.Spec{ID: id, Java: bin, Args: args, Dir: in.dir, Socket: m.launcher.socketPath(id), StopTimeout: 60, MemoryMB: in.cfg.RAMMB}
	_, heapMB := heapSizes(in.cfg.RAMMB)
	in.logf("Starting %s %s with up to %d MB RAM, %d MB of it for the world (Java %d)", in.cfg.Type, in.cfg.Version, in.cfg.RAMMB, heapMB, major)
	in.mu.Unlock()

	conn, err := m.spawn(id, in.dir, spec)

	in.mu.Lock()
	defer in.mu.Unlock()
	if err != nil {
		if in.gen == gen && in.state == StateStarting {
			fail(err)
		}
		return
	}
	if in.gen != gen || in.state != StateStarting {
		conn.Close()
		m.launcher.kill(id, 0)
		return
	}
	m.attachLocked(in, conn, true)
}

func (m *Manager) spawn(id, dir string, spec mcrun.Spec) (net.Conn, error) {
	if err := m.launcher.prepare(dir); err != nil {
		return nil, err
	}
	os.Remove(spec.Socket)
	if err := m.launcher.start(id, spec); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		c, err := net.DialTimeout("unix", spec.Socket, time.Second)
		if err == nil {
			return c, nil
		}
		if time.Now().After(deadline) {
			m.launcher.kill(id, 0)
			return nil, errors.New("the server process did not come up")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *Manager) reattach(in *Instance) {
	c, err := net.DialTimeout("unix", m.launcher.socketPath(in.cfg.ID), time.Second)
	if err != nil {
		return
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	m.attachLocked(in, c, false)
}

func (m *Manager) attachLocked(in *Instance, conn net.Conn, fresh bool) {
	dec := json.NewDecoder(bufio.NewReaderSize(conn, 64*1024))
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var hello mcrun.Msg
	if err := dec.Decode(&hello); err != nil || hello.Type != "hello" {
		conn.Close()
		if fresh {
			in.lastError = "the server process did not respond"
			in.logf("Could not start: %s", in.lastError)
			in.setState(StateCrashed)
			in.emit(EventCrashed, in.lastError)
		}
		return
	}
	conn.SetReadDeadline(time.Time{})
	if !fresh {
		in.stopReq = false
		in.logf("Reconnected to the running server.")
	}
	for _, l := range hello.Backlog {
		in.console.Line(l)
	}
	in.link = &link{conn: conn, enc: json.NewEncoder(conn)}
	in.runnerPid = hello.Runner
	in.exited = make(chan struct{})
	in.startedAt = time.Unix(hello.Started, 0).UTC()
	in.proc, _ = process.NewProcess(int32(hello.Pid))
	in.tpsMode = ""
	if hello.Done {
		in.setState(StateRunning)
	} else if in.state != StateStarting {
		in.setState(StateStarting)
	}
	go m.readLink(in, in.link, dec)
}

func (m *Manager) readLink(in *Instance, l *link, dec *json.Decoder) {
	code := -1
	gotExit := false
	for {
		var msg mcrun.Msg
		if err := dec.Decode(&msg); err != nil {
			break
		}
		switch msg.Type {
		case "line":
			in.console.Line(msg.Data)
			if who := joinedPlayer(msg.Data); who != "" {
				in.mu.Lock()
				in.emit(EventJoined, who)
				in.mu.Unlock()
			}
		case "done":
			in.mu.Lock()
			if in.state == StateStarting {
				in.setState(StateRunning)
				in.emit(EventStarted, "")
			}
			in.mu.Unlock()
		case "exit":
			code = msg.Code
			gotExit = true
		}
	}
	l.conn.Close()
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.link != l || in.detached {
		return
	}
	if !gotExit && !in.m.launcher.keepOnShutdown() {
		in.m.launcher.kill(in.cfg.ID, in.runnerPid)
	}
	in.link = nil
	in.proc = nil
	in.runnerPid = 0
	exited := in.exited
	if in.stopReq {
		in.logf("Server stopped.")
		in.setState(StateStopped)
		if !in.restartPending {
			in.emit(EventStopped, "")
		}
	} else {
		msg := fmt.Sprintf("Server exited unexpectedly (exit code %d)", code)
		if !gotExit {
			msg = "Server process ended unexpectedly"
		}
		if in.checkWorld() != nil || (in.worldExisted && !in.worldIsDir()) {
			msg = errWorld.Error()
		}
		in.lastError = msg
		in.logf("%s", msg)
		in.setState(StateCrashed)
		in.emit(EventCrashed, msg)
	}
	close(exited)
}

func (in *Instance) stopLocked() error {
	switch in.state {
	case StateStarting, StateRunning:
	case StateStopping:
		return nil
	default:
		return conflict("server is %s", in.state)
	}
	in.stopReq = true
	if in.link == nil {
		in.gen++
		in.setState(StateStopped)
		return nil
	}
	in.setState(StateStopping)
	in.logf("Stopping server...")
	in.link.send("stop")
	exited := in.exited
	go func() {
		select {
		case <-exited:
		case <-time.After(60 * time.Second):
			in.logf("Server did not stop within 60 seconds, killing it.")
			in.mu.Lock()
			pid := in.runnerPid
			in.mu.Unlock()
			in.m.launcher.kill(in.cfg.ID, pid)
		}
	}()
	return nil
}

func (in *Instance) killLocked() error {
	in.restartPending = false
	if in.link == nil {
		if in.state == StateStarting {
			in.stopReq = true
			in.gen++
			in.setState(StateStopped)
			return nil
		}
		return conflict("server is not running")
	}
	in.stopReq = true
	in.logf("Killing server process.")
	return in.m.launcher.kill(in.cfg.ID, in.runnerPid)
}

func (in *Instance) live() bool {
	return in.link != nil && in.state == StateRunning
}

func (in *Instance) sendQuiet(cmd string) error {
	in.mu.Lock()
	l := in.link
	in.mu.Unlock()
	if l == nil {
		return conflict("server is not running")
	}
	return l.send(cmd)
}

func (in *Instance) command(cmd string) error {
	cmd = strings.TrimRight(cmd, "\r\n")
	if strings.ContainsAny(cmd, "\r\n") {
		return badRequest("command must be a single line")
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.link == nil || (in.state != StateRunning && in.state != StateStarting) {
		return conflict("server is not running")
	}
	in.console.Line("> " + cmd)
	if err := in.link.send(cmd); err != nil {
		return err
	}
	if c := strings.TrimPrefix(strings.TrimSpace(cmd), "/"); c == "stop" || c == "end" {
		in.stopReq = true
		in.restartPending = false
		in.setState(StateStopping)
	}
	return nil
}

var (
	colorRe = regexp.MustCompile(`§.`)
	listRe  = regexp.MustCompile(`There are (\d+)(?: of a max of |/| out of maximum )(\d+) players online[.:]?\s*(.*)`)
	numRe   = regexp.MustCompile(`\*?(\d+(?:\.\d+)?)`)
	msptRe  = regexp.MustCompile(`Average time per tick: ([0-9.]+)\s*ms`)
	rateRe  = regexp.MustCompile(`Target tick rate: ([0-9.]+)`)
)

func (in *Instance) poll(active bool) {
	in.mu.Lock()
	state := in.state
	if !active {
		state = StateStopped
	}
	proc := in.proc
	cfg := in.cfg
	client := in.rcon
	due := time.Since(in.lastRcon) >= 9*time.Second
	if state != StateRunning && client != nil {
		in.rcon = nil
	}
	in.mu.Unlock()

	if state != StateRunning && client != nil {
		client.Close()
		client = nil
	}
	if state != StateRunning && state != StateStarting {
		return
	}
	var cpu float64
	var mem uint64
	if proc != nil {
		if p, err := proc.Percent(0); err == nil {
			cpu = p / float64(runtime.NumCPU())
		}
		if mi, err := proc.MemoryInfo(); err == nil {
			mem = mi.RSS
		}
	}
	in.mu.Lock()
	in.cpu, in.mem = cpu, mem
	in.mu.Unlock()

	if state != StateRunning || !due {
		return
	}
	if client == nil {
		c, err := rcon.Dial(fmt.Sprintf("127.0.0.1:%d", cfg.RconPort), cfg.RconPassword, 3*time.Second)
		if err != nil {
			return
		}
		client = c
	}
	out, err := client.Command("list")
	if err != nil {
		client.Close()
		in.mu.Lock()
		in.rcon = nil
		in.mu.Unlock()
		return
	}
	count, max, players := parseList(out)
	in.mu.Lock()
	mode := in.tpsMode
	in.mu.Unlock()
	if mode == "" {
		if cfg.Type == "paper" {
			mode = "paper"
		} else {
			mode = "tick"
		}
	}
	tps, mode := queryTPS(client, mode)
	in.mu.Lock()
	in.lastRcon = time.Now()
	if in.state == StateRunning {
		in.rcon = client
		in.playerCount, in.maxPlayers, in.players = count, max, players
		in.tps = tps
		in.tpsMode = mode
	} else {
		client.Close()
	}
	in.mu.Unlock()
}

func parseList(out string) (int, int, []string) {
	out = colorRe.ReplaceAllString(out, "")
	m := listRe.FindStringSubmatch(out)
	if m == nil {
		return 0, 0, nil
	}
	count, _ := strconv.Atoi(m[1])
	max, _ := strconv.Atoi(m[2])
	players := []string{}
	for _, p := range strings.Split(m[3], ",") {
		if p = strings.TrimSpace(p); p != "" {
			players = append(players, p)
		}
	}
	return count, max, players
}

func queryTPS(c *rcon.Client, mode string) (*float64, string) {
	switch mode {
	case "paper":
		out, err := c.Command("tps")
		if err != nil {
			return nil, mode
		}
		out = colorRe.ReplaceAllString(out, "")
		_, rest, ok := strings.Cut(out, ":")
		if !ok {
			return nil, "none"
		}
		if m := numRe.FindStringSubmatch(rest); m != nil {
			v, _ := strconv.ParseFloat(m[1], 64)
			return &v, mode
		}
		return nil, mode
	case "tick":
		out, err := c.Command("tick query")
		if err != nil {
			return nil, mode
		}
		ms := msptRe.FindStringSubmatch(out)
		if ms == nil {
			return nil, "none"
		}
		mspt, _ := strconv.ParseFloat(ms[1], 64)
		target := 20.0
		if r := rateRe.FindStringSubmatch(out); r != nil {
			target, _ = strconv.ParseFloat(r[1], 64)
		}
		v := target
		if mspt > 0 && 1000/mspt < target {
			v = 1000 / mspt
		}
		return &v, mode
	}
	return nil, mode
}
