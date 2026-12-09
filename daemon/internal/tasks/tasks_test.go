package tasks

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/servers"
)

type fakeServers struct {
	mu    sync.Mutex
	state map[string]servers.State
	cmds  []string
}

func (f *fakeServers) Get(id string) (servers.View, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st, ok := f.state[id]
	if !ok {
		return servers.View{}, errors.New("not found")
	}
	return servers.View{ID: id, Name: "Srv " + id, State: st}, nil
}

func (f *fakeServers) set(id string, st servers.State) {
	f.mu.Lock()
	f.state[id] = st
	f.mu.Unlock()
}

func (f *fakeServers) Start(id string) error {
	f.set(id, servers.StateStarting)
	go func() { time.Sleep(20 * time.Millisecond); f.set(id, servers.StateRunning) }()
	return nil
}

func (f *fakeServers) Stop(id string) error {
	f.set(id, servers.StateStopping)
	go func() { time.Sleep(20 * time.Millisecond); f.set(id, servers.StateStopped) }()
	return nil
}

func (f *fakeServers) Restart(id string) error {
	f.set(id, servers.StateStopping)
	go func() {
		time.Sleep(20 * time.Millisecond)
		f.set(id, servers.StateStarting)
		time.Sleep(20 * time.Millisecond)
		f.set(id, servers.StateRunning)
	}()
	return nil
}

func (f *fakeServers) Command(id, cmd string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, id+":"+cmd)
	return nil
}

func (f *fakeServers) StartBackup(id string) (*jobs.Job, error) {
	return jobs.New().Start("backup", id, "Backup", func(j *jobs.Job) error { return nil }), nil
}

func newManager(t *testing.T) (*Manager, *fakeServers) {
	f := &fakeServers{state: map[string]servers.State{"a": servers.StateStopped, "b": servers.StateRunning}}
	m, err := New(t.TempDir(), f)
	if err != nil {
		t.Fatal(err)
	}
	m.poll = 5 * time.Millisecond
	return m, f
}

func waitDone(t *testing.T, m *Manager, id string) View {
	for i := 0; i < 400; i++ {
		v, _ := m.Get(id)
		if !v.Running && v.LastRun != nil && v.LastRun.Status != "running" {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task did not finish")
	return View{}
}

func TestNextRun(t *testing.T) {
	loc := time.FixedZone("x", 0)
	from := time.Date(2026, 12, 9, 10, 0, 0, 0, loc)
	if got := NextRun(Schedule{Kind: "daily", Time: "04:00"}, from); !got.Equal(time.Date(2026, 12, 10, 4, 0, 0, 0, loc)) {
		t.Fatalf("daily %v", got)
	}
	if got := NextRun(Schedule{Kind: "daily", Time: "12:30"}, from); !got.Equal(time.Date(2026, 12, 9, 12, 30, 0, 0, loc)) {
		t.Fatalf("daily later today %v", got)
	}
	if got := NextRun(Schedule{Kind: "daily", Time: "04:00", Days: []int{0}}, from); got.Weekday() != time.Sunday || got.Day() != 13 {
		t.Fatalf("sunday %v", got)
	}
	if got := NextRun(Schedule{Kind: "interval", Every: 15}, from); !got.Equal(from.Add(15 * time.Minute)) {
		t.Fatalf("interval %v", got)
	}
	if got := NextRun(Schedule{Kind: "manual"}, from); !got.IsZero() {
		t.Fatalf("manual %v", got)
	}
}

func TestValidate(t *testing.T) {
	m, _ := newManager(t)
	bad := []Task{
		{Name: "", Schedule: Schedule{Kind: "manual"}, Steps: []Step{{Kind: "wait", Seconds: 1}}},
		{Name: "x", Schedule: Schedule{Kind: "daily", Time: "25:00"}, Steps: []Step{{Kind: "wait", Seconds: 1}}},
		{Name: "x", Schedule: Schedule{Kind: "manual"}},
		{Name: "x", Schedule: Schedule{Kind: "manual"}, Steps: []Step{{Kind: "command", Server: "zzz", Command: "say hi"}}},
		{Name: "x", Schedule: Schedule{Kind: "manual"}, Steps: []Step{{Kind: "command", Server: "b", Command: "say\nop me"}}},
		{Name: "x", Schedule: Schedule{Kind: "manual"}, Steps: []Step{{Kind: "nuke"}}},
	}
	for i, b := range bad {
		if _, err := m.Create(b); err == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
	v, err := m.Create(Task{Name: " Nightly ", Enabled: true, Schedule: Schedule{Kind: "daily", Time: "04:00", Days: []int{0, 1, 2, 3, 4, 5, 6}}, Steps: []Step{{Kind: "command", Server: "b", Command: "/say hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "Nightly" || v.Steps[0].Command != "say hi" || v.Schedule.Days != nil || v.Next == nil {
		t.Fatalf("normalised %+v", v)
	}
	m2, err := New(m.WorkDir, m.srv)
	if err != nil || len(m2.List()) != 1 {
		t.Fatalf("reload %v %d", err, len(m2.List()))
	}
}

func TestRunSteps(t *testing.T) {
	m, f := newManager(t)
	v, err := m.Create(Task{Name: "Restart", Schedule: Schedule{Kind: "manual"}, Steps: []Step{
		{Kind: "start", Server: "a"},
		{Kind: "command", Server: "a", Command: "say restarting"},
		{Kind: "wait", Seconds: 1},
		{Kind: "shell", Command: "echo hello from shell"},
		{Kind: "restart", Server: "a"},
		{Kind: "backup", Server: "b"},
		{Kind: "stop", Server: "a"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunNow(context.Background(), v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunNow(context.Background(), v.ID); !errors.Is(err, ErrRunning) {
		t.Fatalf("second run %v", err)
	}
	done := waitDone(t, m, v.ID)
	if done.LastRun.Status != "done" {
		t.Fatalf("status %s %s %v", done.LastRun.Status, done.LastRun.Error, done.LastRun.Log)
	}
	if !strings.Contains(strings.Join(done.LastRun.Log, "\n"), "hello from shell") {
		t.Fatalf("log %v", done.LastRun.Log)
	}
	if len(f.cmds) != 1 || f.cmds[0] != "a:say restarting" {
		t.Fatalf("cmds %v", f.cmds)
	}
	if st, _ := f.Get("a"); st.State != servers.StateStopped {
		t.Fatalf("a is %s", st.State)
	}
}

func TestParallelAndStop(t *testing.T) {
	m, _ := newManager(t)
	var ids []string
	for i := 0; i < 5; i++ {
		v, err := m.Create(Task{Name: "Long", Schedule: Schedule{Kind: "manual"}, Steps: []Step{{Kind: "wait", Seconds: 60}}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, v.ID)
		if _, err := m.RunNow(context.Background(), v.ID); err != nil {
			t.Fatal(err)
		}
	}
	running := 0
	for _, v := range m.List() {
		if v.Running {
			running++
		}
	}
	if running != 5 {
		t.Fatalf("%d running", running)
	}
	for _, id := range ids {
		m.Stop(id)
	}
	for _, id := range ids {
		if v := waitDone(t, m, id); v.LastRun.Status != "stopped" {
			t.Fatalf("status %s", v.LastRun.Status)
		}
	}
}

func TestStopOnError(t *testing.T) {
	m, f := newManager(t)
	v, _ := m.Create(Task{Name: "Fails", Schedule: Schedule{Kind: "manual"}, Steps: []Step{
		{Kind: "shell", Command: "exit 3"},
		{Kind: "command", Server: "b", Command: "say after"},
	}})
	m.RunNow(context.Background(), v.ID)
	done := waitDone(t, m, v.ID)
	if done.LastRun.Status != "failed" || !strings.Contains(done.LastRun.Error, "code 3") || len(f.cmds) != 0 {
		t.Fatalf("%+v %v", done.LastRun, f.cmds)
	}
	v.KeepGoing = true
	m.Update(v.ID, v.Task)
	m.RunNow(context.Background(), v.ID)
	waitDone(t, m, v.ID)
	if len(f.cmds) != 1 {
		t.Fatalf("keep going cmds %v", f.cmds)
	}
}
