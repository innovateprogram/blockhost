package jobs

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"
)

type Status string

const (
	Running Status = "running"
	Done    Status = "done"
	Failed  Status = "failed"
)

type Job struct {
	mu       sync.Mutex
	id       string
	kind     string
	target   string
	title    string
	status   Status
	lines    []string
	err      string
	started  time.Time
	finished time.Time
}

type View struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Target   string     `json:"target,omitempty"`
	Title    string     `json:"title"`
	Status   Status     `json:"status"`
	Error    string     `json:"error,omitempty"`
	Lines    []string   `json:"lines"`
	Next     int        `json:"next"`
	Started  time.Time  `json:"started"`
	Finished *time.Time `json:"finished,omitempty"`
}

func (j *Job) Log(s string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lines = append(j.lines, s)
	if len(j.lines) > 5000 {
		j.lines = j.lines[len(j.lines)-5000:]
	}
}

func (j *Job) View(from int) View {
	j.mu.Lock()
	defer j.mu.Unlock()
	if from < 0 || from > len(j.lines) {
		from = len(j.lines)
	}
	v := View{
		ID: j.id, Kind: j.kind, Target: j.target, Title: j.title, Status: j.status, Error: j.err,
		Lines: append([]string{}, j.lines[from:]...), Next: len(j.lines), Started: j.started,
	}
	if !j.finished.IsZero() {
		f := j.finished
		v.Finished = &f
	}
	return v
}

func (j *Job) Running() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status == Running
}

type Jobs struct {
	mu   sync.Mutex
	jobs map[string]*Job
}

func New() *Jobs {
	return &Jobs{jobs: map[string]*Job{}}
}

func (s *Jobs) Start(kind, target, title string, fn func(j *Job) error) *Job {
	b := make([]byte, 6)
	rand.Read(b)
	j := &Job{id: hex.EncodeToString(b), kind: kind, target: target, title: title, status: Running, started: time.Now().UTC()}
	s.mu.Lock()
	s.jobs[j.id] = j
	s.trim()
	s.mu.Unlock()
	go func() {
		err := fn(j)
		j.mu.Lock()
		defer j.mu.Unlock()
		j.finished = time.Now().UTC()
		if err != nil {
			j.status = Failed
			j.err = err.Error()
			j.lines = append(j.lines, "Error: "+err.Error())
		} else {
			j.status = Done
		}
	}()
	return j
}

func (s *Jobs) trim() {
	if len(s.jobs) <= 50 {
		return
	}
	all := make([]*Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		all = append(all, j)
	}
	sort.Slice(all, func(a, b int) bool { return all[a].started.Before(all[b].started) })
	for _, j := range all[:len(all)-50] {
		if !j.Running() {
			delete(s.jobs, j.id)
		}
	}
}

func (s *Jobs) Get(id string) (*Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[id]
	return j, ok
}

func (s *Jobs) Active(kind, target string) *Job {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.kind == kind && j.target == target && j.Running() {
			return j
		}
	}
	return nil
}

func (s *Jobs) List(target string) []View {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []View{}
	for _, j := range s.jobs {
		if target == "" || j.target == target {
			v := j.View(0)
			v.Lines = nil
			out = append(out, v)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Started.After(out[b].Started) })
	return out
}
