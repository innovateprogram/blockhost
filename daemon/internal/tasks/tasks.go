package tasks

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/servers"
)

type Servers interface {
	Get(id string) (servers.View, error)
	Start(id string) error
	Stop(id string) error
	Restart(id string) error
	Command(id, cmd string) error
	StartBackup(id string) (*jobs.Job, error)
}

type Step struct {
	Kind    string `json:"kind"`
	Server  string `json:"server,omitempty"`
	Command string `json:"command,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
}

type Schedule struct {
	Kind  string `json:"kind"`
	Time  string `json:"time,omitempty"`
	Days  []int  `json:"days,omitempty"`
	Every int    `json:"every,omitempty"`
}

type Task struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	Schedule  Schedule  `json:"schedule"`
	Steps     []Step    `json:"steps"`
	KeepGoing bool      `json:"keepGoing"`
	Created   time.Time `json:"created"`
	LastRun   *RunInfo  `json:"lastRun,omitempty"`
}

type RunInfo struct {
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
	Status   string     `json:"status"`
	Error    string     `json:"error,omitempty"`
	Trigger  string     `json:"trigger"`
	Log      []string   `json:"log"`
}

type View struct {
	Task
	Next    *time.Time `json:"next,omitempty"`
	Running bool       `json:"running"`
}

type run struct {
	cancel context.CancelFunc
	info   *RunInfo
}

type Manager struct {
	mu      sync.Mutex
	file    string
	srv     Servers
	tasks   map[string]*Task
	next    map[string]time.Time
	runs    map[string]*run
	Shell   string
	WorkDir string
	now     func() time.Time
	poll    time.Duration
}

const (
	maxSteps   = 50
	maxLog     = 400
	maxTasks   = 200
	stepWait   = 10 * time.Minute
	shellLimit = 30 * time.Minute
)

var Kinds = map[string]bool{"command": true, "shell": true, "wait": true, "start": true, "stop": true, "restart": true, "backup": true}

func New(dataDir string, srv Servers) (*Manager, error) {
	m := &Manager{
		file:    filepath.Join(dataDir, "tasks.json"),
		srv:     srv,
		tasks:   map[string]*Task{},
		next:    map[string]time.Time{},
		runs:    map[string]*run{},
		Shell:   "/bin/sh",
		WorkDir: dataDir,
		now:     time.Now,
		poll:    2 * time.Second,
	}
	b, err := os.ReadFile(m.file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if len(b) > 0 {
		var list []*Task
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, fmt.Errorf("tasks.json: %w", err)
		}
		now := m.now()
		for _, t := range list {
			if t.LastRun != nil && t.LastRun.Status == "running" {
				t.LastRun.Status = "failed"
				t.LastRun.Error = "BlockHost restarted while this task was running"
			}
			m.tasks[t.ID] = t
			m.next[t.ID] = NextRun(t.Schedule, now)
		}
	}
	return m, nil
}

func (m *Manager) saveLocked() error {
	list := m.sortedLocked()
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file)
}

func (m *Manager) sortedLocked() []*Task {
	list := make([]*Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Created.Equal(list[j].Created) {
			return list[i].ID < list[j].ID
		}
		return list[i].Created.Before(list[j].Created)
	})
	return list
}

func (m *Manager) viewLocked(t *Task, withLog bool) View {
	v := View{Task: *t}
	if t.LastRun != nil {
		r := *t.LastRun
		r.Log = append([]string(nil), t.LastRun.Log...)
		if !withLog {
			if len(r.Log) > 20 {
				r.Log = r.Log[len(r.Log)-20:]
			}
		}
		v.LastRun = &r
	}
	if n, ok := m.next[t.ID]; ok && t.Enabled && !n.IsZero() {
		v.Next = &n
	}
	_, v.Running = m.runs[t.ID]
	return v
}

func (m *Manager) List() []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []View{}
	for _, t := range m.sortedLocked() {
		out = append(out, m.viewLocked(t, false))
	}
	return out
}

func (m *Manager) Get(id string) (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return View{}, ErrNotFound
	}
	return m.viewLocked(t, true), nil
}

var ErrNotFound = errors.New("task not found")

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(f, a...)} }

func parseTime(s string) (int, int, bool) {
	h, mm, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, false
	}
	hi, err1 := strconv.Atoi(h)
	mi, err2 := strconv.Atoi(mm)
	if err1 != nil || err2 != nil || hi < 0 || hi > 23 || mi < 0 || mi > 59 {
		return 0, 0, false
	}
	return hi, mi, true
}

func (m *Manager) validate(t *Task) error {
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || len(t.Name) > 60 {
		return invalid("give the task a name of up to 60 characters")
	}
	switch t.Schedule.Kind {
	case "daily":
		if _, _, ok := parseTime(t.Schedule.Time); !ok {
			return invalid("enter the time as HH:MM, for example 04:00")
		}
		seen := map[int]bool{}
		days := []int{}
		for _, d := range t.Schedule.Days {
			if d < 0 || d > 6 {
				return invalid("days must be 0 (Sunday) to 6 (Saturday)")
			}
			if !seen[d] {
				seen[d] = true
				days = append(days, d)
			}
		}
		sort.Ints(days)
		if len(days) == 7 {
			days = nil
		}
		t.Schedule.Days = days
		t.Schedule.Every = 0
	case "interval":
		if t.Schedule.Every < 1 || t.Schedule.Every > 10080 {
			return invalid("repeat every 1 to 10080 minutes")
		}
		t.Schedule.Time = ""
		t.Schedule.Days = nil
	case "manual":
		t.Schedule = Schedule{Kind: "manual"}
	default:
		return invalid("choose when the task runs")
	}
	if len(t.Steps) == 0 {
		return invalid("add at least one step")
	}
	if len(t.Steps) > maxSteps {
		return invalid("a task can have up to %d steps", maxSteps)
	}
	for i := range t.Steps {
		s := &t.Steps[i]
		n := i + 1
		if !Kinds[s.Kind] {
			return invalid("step %d has an unknown type", n)
		}
		s.Command = strings.TrimSpace(s.Command)
		switch s.Kind {
		case "command", "start", "stop", "restart", "backup":
			if s.Server == "" {
				return invalid("step %d: choose a server", n)
			}
			if _, err := m.srv.Get(s.Server); err != nil {
				return invalid("step %d: that server does not exist", n)
			}
		default:
			s.Server = ""
		}
		switch s.Kind {
		case "command":
			s.Command = strings.TrimPrefix(s.Command, "/")
			if s.Command == "" || len(s.Command) > 1000 || strings.ContainsAny(s.Command, "\r\n") {
				return invalid("step %d: enter one console command", n)
			}
		case "shell":
			if s.Command == "" || len(s.Command) > 4000 {
				return invalid("step %d: enter a terminal command", n)
			}
		default:
			s.Command = ""
		}
		if s.Kind == "wait" {
			if s.Seconds < 1 || s.Seconds > 86400 {
				return invalid("step %d: wait 1 second to 24 hours", n)
			}
		} else {
			s.Seconds = 0
		}
	}
	return nil
}

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *Manager) Create(t Task) (View, error) {
	if err := m.validate(&t); err != nil {
		return View{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tasks) >= maxTasks {
		return View{}, invalid("you can have up to %d tasks", maxTasks)
	}
	t.ID = newID()
	t.Created = m.now()
	t.LastRun = nil
	m.tasks[t.ID] = &t
	m.next[t.ID] = NextRun(t.Schedule, m.now())
	if err := m.saveLocked(); err != nil {
		return View{}, err
	}
	return m.viewLocked(&t, false), nil
}

func (m *Manager) Update(id string, t Task) (View, error) {
	if err := m.validate(&t); err != nil {
		return View{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.tasks[id]
	if !ok {
		return View{}, ErrNotFound
	}
	t.ID = id
	t.Created = old.Created
	t.LastRun = old.LastRun
	m.tasks[id] = &t
	m.next[id] = NextRun(t.Schedule, m.now())
	if err := m.saveLocked(); err != nil {
		return View{}, err
	}
	return m.viewLocked(&t, false), nil
}

func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tasks[id]; !ok {
		return ErrNotFound
	}
	if r, ok := m.runs[id]; ok {
		r.cancel()
	}
	delete(m.tasks, id)
	delete(m.next, id)
	return m.saveLocked()
}

func NextRun(s Schedule, from time.Time) time.Time {
	switch s.Kind {
	case "interval":
		if s.Every < 1 {
			return time.Time{}
		}
		return from.Add(time.Duration(s.Every) * time.Minute)
	case "daily":
		h, mi, ok := parseTime(s.Time)
		if !ok {
			return time.Time{}
		}
		for d := 0; d <= 7; d++ {
			day := from.AddDate(0, 0, d)
			c := time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, from.Location())
			if !c.After(from) {
				continue
			}
			if len(s.Days) == 0 {
				return c
			}
			for _, wd := range s.Days {
				if int(c.Weekday()) == wd {
					return c
				}
			}
		}
	}
	return time.Time{}
}

func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			for _, r := range m.runs {
				r.cancel()
			}
			m.mu.Unlock()
			return
		case <-t.C:
		}
		m.tick(ctx)
	}
}

func (m *Manager) tick(ctx context.Context) {
	now := m.now()
	m.mu.Lock()
	var due []string
	for id, t := range m.tasks {
		n := m.next[id]
		if !t.Enabled || n.IsZero() || now.Before(n) {
			continue
		}
		m.next[id] = NextRun(t.Schedule, now)
		due = append(due, id)
	}
	m.mu.Unlock()
	for _, id := range due {
		if _, err := m.start(ctx, id, "schedule"); err != nil && !errors.Is(err, ErrRunning) {
			log.Printf("task %s: %v", id, err)
		}
	}
}

var ErrRunning = errors.New("this task is already running")

func (m *Manager) RunNow(ctx context.Context, id string) (View, error) {
	return m.start(ctx, id, "manual")
}

func (m *Manager) start(ctx context.Context, id, trigger string) (View, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return View{}, ErrNotFound
	}
	if _, busy := m.runs[id]; busy {
		if trigger == "schedule" {
			m.appendLocked(t, "Skipped a scheduled run because the previous run is still going.")
		}
		return m.viewLocked(t, false), ErrRunning
	}
	rctx, cancel := context.WithCancel(ctx)
	info := &RunInfo{Started: m.now(), Status: "running", Trigger: trigger}
	t.LastRun = info
	m.runs[id] = &run{cancel: cancel, info: info}
	steps := append([]Step(nil), t.Steps...)
	keep := t.KeepGoing
	name := t.Name
	go m.execute(rctx, cancel, id, name, steps, keep, info)
	return m.viewLocked(t, false), nil
}

func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return nil
	}
	r.cancel()
	return nil
}

func (m *Manager) appendLocked(t *Task, line string) {
	if t.LastRun == nil {
		return
	}
	t.LastRun.Log = append(t.LastRun.Log, line)
	if len(t.LastRun.Log) > maxLog {
		t.LastRun.Log = t.LastRun.Log[len(t.LastRun.Log)-maxLog:]
	}
}

func (m *Manager) logf(info *RunInfo, f string, a ...any) {
	line := m.now().Format("15:04:05") + "  " + fmt.Sprintf(f, a...)
	m.mu.Lock()
	info.Log = append(info.Log, line)
	if len(info.Log) > maxLog {
		info.Log = info.Log[len(info.Log)-maxLog:]
	}
	m.mu.Unlock()
}

func (m *Manager) execute(ctx context.Context, cancel context.CancelFunc, id, name string, steps []Step, keep bool, info *RunInfo) {
	defer cancel()
	m.logf(info, "Started %q (%d steps)", name, len(steps))
	var failed []string
	for i, s := range steps {
		if ctx.Err() != nil {
			break
		}
		m.logf(info, "Step %d: %s", i+1, describe(s, m.srv))
		if err := m.step(ctx, s, info); err != nil {
			if ctx.Err() != nil {
				break
			}
			m.logf(info, "Step %d failed: %v", i+1, err)
			failed = append(failed, fmt.Sprintf("step %d: %v", i+1, err))
			if !keep {
				break
			}
		}
	}
	now := m.now()
	m.mu.Lock()
	info.Finished = &now
	switch {
	case ctx.Err() != nil && len(failed) == 0:
		info.Status = "stopped"
		info.Error = "stopped before it finished"
	case len(failed) > 0:
		info.Status = "failed"
		info.Error = strings.Join(failed, "; ")
	default:
		info.Status = "done"
	}
	info.Log = append(info.Log, now.Format("15:04:05")+"  Finished: "+info.Status)
	delete(m.runs, id)
	err := m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		log.Printf("tasks: save: %v", err)
	}
}

func describe(s Step, srv Servers) string {
	name := s.Server
	if v, err := srv.Get(s.Server); err == nil {
		name = v.Name
	}
	switch s.Kind {
	case "command":
		return fmt.Sprintf("console command on %s: %s", name, s.Command)
	case "shell":
		return "terminal command: " + s.Command
	case "wait":
		return fmt.Sprintf("wait %s", (time.Duration(s.Seconds) * time.Second).String())
	case "backup":
		return "back up " + name
	default:
		return s.Kind + " " + name
	}
}

func (m *Manager) sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *Manager) waitState(ctx context.Context, id string, done func(servers.View) (bool, error)) error {
	deadline := m.now().Add(stepWait)
	for {
		v, err := m.srv.Get(id)
		if err != nil {
			return err
		}
		ok, err := done(v)
		if err != nil || ok {
			return err
		}
		if m.now().After(deadline) {
			return fmt.Errorf("gave up after %s, the server is %s", stepWait, v.State)
		}
		if err := m.sleep(ctx, m.poll); err != nil {
			return err
		}
	}
}

func running(v servers.View) (bool, error) {
	switch v.State {
	case servers.StateRunning:
		return true, nil
	case servers.StateCrashed:
		return false, fmt.Errorf("the server crashed: %s", v.Error)
	case servers.StateStopped:
		return false, errors.New("the server stopped instead of starting")
	}
	return false, nil
}

func (m *Manager) step(ctx context.Context, s Step, info *RunInfo) error {
	switch s.Kind {
	case "wait":
		return m.sleep(ctx, time.Duration(s.Seconds)*time.Second)
	case "command":
		v, err := m.srv.Get(s.Server)
		if err != nil {
			return err
		}
		if v.State != servers.StateRunning {
			return fmt.Errorf("%s is %s, not running", v.Name, v.State)
		}
		return m.srv.Command(s.Server, s.Command)
	case "start":
		v, err := m.srv.Get(s.Server)
		if err != nil {
			return err
		}
		if v.State == servers.StateRunning {
			m.logf(info, "%s is already running", v.Name)
			return nil
		}
		if v.State != servers.StateStarting {
			if err := m.srv.Start(s.Server); err != nil {
				return err
			}
		}
		started := false
		return m.waitState(ctx, s.Server, func(v servers.View) (bool, error) {
			if v.State == servers.StateStarting {
				started = true
			}
			if v.State == servers.StateStopped && !started {
				return false, nil
			}
			return running(v)
		})
	case "stop":
		v, err := m.srv.Get(s.Server)
		if err != nil {
			return err
		}
		if v.State == servers.StateStopped || v.State == servers.StateCrashed {
			m.logf(info, "%s is already stopped", v.Name)
			return nil
		}
		if err := m.srv.Stop(s.Server); err != nil {
			return err
		}
		return m.waitState(ctx, s.Server, func(v servers.View) (bool, error) {
			return v.State == servers.StateStopped || v.State == servers.StateCrashed, nil
		})
	case "restart":
		before, err := m.srv.Get(s.Server)
		if err != nil {
			return err
		}
		if err := m.srv.Restart(s.Server); err != nil {
			return err
		}
		left := before.State != servers.StateRunning
		return m.waitState(ctx, s.Server, func(v servers.View) (bool, error) {
			if v.State != servers.StateRunning {
				left = true
			}
			if v.State == servers.StateRunning && (left || (v.StartedAt != nil && before.StartedAt != nil && v.StartedAt.After(*before.StartedAt))) {
				return true, nil
			}
			if v.State == servers.StateCrashed {
				return false, fmt.Errorf("the server crashed: %s", v.Error)
			}
			return false, nil
		})
	case "backup":
		j, err := m.srv.StartBackup(s.Server)
		if err != nil {
			return err
		}
		for j.Running() {
			if err := m.sleep(ctx, m.poll); err != nil {
				return err
			}
		}
		if v := j.View(0); v.Status == jobs.Failed {
			if v.Error != "" {
				return errors.New(v.Error)
			}
			return errors.New("the backup failed")
		}
		return nil
	case "shell":
		return m.shell(ctx, s.Command, info)
	}
	return fmt.Errorf("unknown step %q", s.Kind)
}

func (m *Manager) shell(ctx context.Context, command string, info *RunInfo) error {
	ctx, cancel := context.WithTimeout(ctx, shellLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.Shell, "-c", command)
	cmd.Dir = m.WorkDir
	cmd.Env = append(os.Environ(), "BLOCKHOST_TASK=1")
	cmd.WaitDelay = 5 * time.Second
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			m.logf(info, "  %s", sc.Text())
		}
		io.Copy(io.Discard, pr)
		close(done)
	}()
	err := cmd.Wait()
	pw.Close()
	<-done
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("took longer than %s and was stopped", shellLimit)
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fmt.Errorf("exited with code %d", ee.ExitCode())
		}
		return err
	}
	return nil
}
