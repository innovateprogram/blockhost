package mcrun

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const backlogSize = 2000

type Spec struct {
	ID          string   `json:"id"`
	Java        string   `json:"java"`
	Args        []string `json:"args"`
	Dir         string   `json:"dir"`
	Socket      string   `json:"socket"`
	StopTimeout int      `json:"stopTimeout"`
	MemoryMB    int      `json:"memoryMB,omitempty"`
}

type Msg struct {
	Type    string   `json:"t"`
	Data    string   `json:"d,omitempty"`
	Code    int      `json:"code,omitempty"`
	Pid     int      `json:"pid,omitempty"`
	Runner  int      `json:"runner,omitempty"`
	Started int64    `json:"started,omitempty"`
	Done    bool     `json:"done,omitempty"`
	Backlog []string `json:"backlog,omitempty"`
}

var doneRe = regexp.MustCompile(`Done \([0-9.,]+m?s\)!`)

type client struct {
	conn net.Conn
	out  chan Msg
}

type runner struct {
	spec    Spec
	mu      sync.Mutex
	lines   []string
	start   int
	done    bool
	clients map[*client]struct{}
	stdin   io.WriteCloser
	pid     int
	started time.Time
	writers sync.WaitGroup
	closed  bool
}

func ReadSpec(path string) (Spec, error) {
	var s Spec
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.Java == "" || s.Dir == "" || s.Socket == "" {
		return s, errors.New("incomplete launch spec")
	}
	if s.StopTimeout <= 0 {
		s.StopTimeout = 60
	}
	return s, nil
}

func Main(specPath string) int {
	spec, err := ReadSpec(specPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "mc-run:", err)
		return 2
	}
	r := &runner{spec: spec, clients: map[*client]struct{}{}}
	code, err := r.run()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mc-run:", err)
		return 2
	}
	if code != 0 {
		return 1
	}
	return 0
}

func (r *runner) run() (int, error) {
	os.Remove(r.spec.Socket)
	l, err := net.Listen("unix", r.spec.Socket)
	if err != nil {
		return 0, err
	}
	defer os.Remove(r.spec.Socket)
	defer l.Close()
	os.Chmod(r.spec.Socket, 0o600)

	cmd := exec.Command(r.spec.Java, r.spec.Args...)
	cmd.Dir = r.spec.Dir
	cmd.Env = []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + r.spec.Dir,
		"TERM=dumb",
		"LANG=C.UTF-8",
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return 0, err
	}
	cmd.Stdout = pw
	cmd.Stderr = pw
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return 0, err
	}
	pw.Close()
	r.mu.Lock()
	r.stdin = stdin
	r.pid = cmd.Process.Pid
	r.started = time.Now()
	r.mu.Unlock()

	go r.accept(l)
	outDone := make(chan struct{})
	go r.readOutput(pr, outDone)

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	var killTimer <-chan time.Time
	var waitErr error
loop:
	for {
		select {
		case <-sigs:
			if killTimer == nil {
				r.send("stop")
				killTimer = time.After(time.Duration(r.spec.StopTimeout) * time.Second)
			}
		case <-killTimer:
			cmd.Process.Kill()
		case waitErr = <-exited:
			break loop
		}
	}
	select {
	case <-outDone:
	case <-time.After(3 * time.Second):
	}
	code := cmd.ProcessState.ExitCode()
	if waitErr != nil && code == 0 {
		code = -1
	}
	r.finish(code)
	return code, nil
}

func (r *runner) readOutput(f *os.File, done chan struct{}) {
	defer close(done)
	defer f.Close()
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			r.line(strings.TrimRight(line, "\r\n"))
		}
		if err != nil {
			return
		}
	}
}

func (r *runner) line(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) < backlogSize {
		r.lines = append(r.lines, s)
	} else {
		r.lines[r.start] = s
		r.start = (r.start + 1) % backlogSize
	}
	r.broadcast(Msg{Type: "line", Data: s})
	if !r.done && doneRe.MatchString(s) {
		r.done = true
		r.broadcast(Msg{Type: "done"})
	}
}

func (r *runner) broadcast(m Msg) {
	for c := range r.clients {
		select {
		case c.out <- m:
		default:
		}
	}
}

func (r *runner) send(cmd string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stdin != nil {
		io.WriteString(r.stdin, cmd+"\n")
	}
}

func (r *runner) finish(code int) {
	r.mu.Lock()
	r.closed = true
	for c := range r.clients {
		select {
		case c.out <- Msg{Type: "exit", Code: code}:
		default:
		}
		close(c.out)
	}
	r.clients = map[*client]struct{}{}
	r.mu.Unlock()
	wait := make(chan struct{})
	go func() {
		r.writers.Wait()
		close(wait)
	}()
	select {
	case <-wait:
	case <-time.After(2 * time.Second):
	}
}

func (r *runner) accept(l net.Listener) {
	for {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		r.serve(conn)
	}
}

func (r *runner) serve(conn net.Conn) {
	c := &client{conn: conn, out: make(chan Msg, 4096)}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		conn.Close()
		return
	}
	backlog := make([]string, 0, len(r.lines))
	backlog = append(backlog, r.lines[r.start:]...)
	backlog = append(backlog, r.lines[:r.start]...)
	c.out <- Msg{Type: "hello", Pid: r.pid, Runner: os.Getpid(), Started: r.started.Unix(), Done: r.done, Backlog: backlog}
	r.clients[c] = struct{}{}
	r.writers.Add(1)
	r.mu.Unlock()

	go func() {
		defer r.writers.Done()
		defer conn.Close()
		enc := json.NewEncoder(conn)
		for m := range c.out {
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := enc.Encode(m); err != nil {
				r.drop(c)
				for range c.out {
				}
				return
			}
		}
	}()
	go func() {
		dec := json.NewDecoder(conn)
		for {
			var m Msg
			if err := dec.Decode(&m); err != nil {
				r.drop(c)
				return
			}
			if m.Type == "cmd" && !strings.ContainsAny(m.Data, "\r\n") {
				r.send(m.Data)
			}
		}
	}()
}

func (r *runner) drop(c *client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.clients[c]; ok {
		delete(r.clients, c)
		close(c.out)
	}
}
