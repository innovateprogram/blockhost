package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Step struct {
	ID   string
	Name string
	Run  func(ctx context.Context) error
}

type Status struct {
	Total   int      `json:"total"`
	Done    int      `json:"done"`
	Pending []string `json:"pending,omitempty"`
	Running string   `json:"running,omitempty"`
	Error   string   `json:"error,omitempty"`
}

type Runner struct {
	mu      sync.Mutex
	file    string
	steps   []Step
	done    map[string]time.Time
	running string
	err     string
	Retry   time.Duration
	Logf    func(format string, args ...any)
}

type saved struct {
	Done map[string]time.Time `json:"done"`
}

func New(dataDir string, steps []Step) *Runner {
	r := &Runner{
		file:  filepath.Join(dataDir, "setup.json"),
		steps: steps,
		done:  map[string]time.Time{},
		Retry: 30 * time.Minute,
		Logf:  log.Printf,
	}
	if b, err := os.ReadFile(r.file); err == nil {
		var s saved
		if json.Unmarshal(b, &s) == nil && s.Done != nil {
			r.done = s.Done
		}
	}
	return r
}

func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := Status{Total: len(r.steps), Running: r.running, Error: r.err}
	for _, s := range r.steps {
		if _, ok := r.done[s.ID]; ok {
			st.Done++
		} else {
			st.Pending = append(st.Pending, s.Name)
		}
	}
	return st
}

func (r *Runner) Run(ctx context.Context) {
	for {
		if r.RunPending(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(r.Retry):
		}
	}
}

func (r *Runner) RunPending(ctx context.Context) bool {
	for _, s := range r.steps {
		r.mu.Lock()
		_, ok := r.done[s.ID]
		if !ok {
			r.running = s.Name
		}
		r.mu.Unlock()
		if ok {
			continue
		}
		r.Logf("setup: %s", s.Name)
		err := s.Run(ctx)
		r.mu.Lock()
		r.running = ""
		if err != nil {
			r.err = fmt.Sprintf("%s: %v", s.Name, err)
			r.mu.Unlock()
			r.Logf("setup: %s failed: %v (will retry)", s.Name, err)
			return false
		}
		r.done[s.ID] = time.Now().UTC()
		r.err = ""
		werr := r.save()
		r.mu.Unlock()
		if werr != nil {
			r.Logf("setup: could not save progress: %v", werr)
		}
	}
	return true
}

func (r *Runner) save() error {
	b, err := json.MarshalIndent(saved{Done: r.done}, "", "  ")
	if err != nil {
		return err
	}
	tmp := r.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.file)
}

func command(ctx context.Context, timeout time.Duration, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := strings.TrimSpace(string(out))
		if i := strings.LastIndex(tail, "\n"); i >= 0 {
			tail = tail[i+1:]
		}
		if tail == "" {
			return err
		}
		return fmt.Errorf("%v: %s", err, tail)
	}
	return nil
}

func installed(ctx context.Context, pkg string) bool {
	out, err := exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Status}", pkg).Output()
	return err == nil && strings.HasSuffix(strings.TrimSpace(string(out)), " installed")
}

func Packages(pkgs ...string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		var missing []string
		for _, p := range pkgs {
			if !installed(ctx, p) {
				missing = append(missing, p)
			}
		}
		if len(missing) == 0 {
			return nil
		}
		if err := command(ctx, 10*time.Minute, "apt-get", "-o", "DPkg::Lock::Timeout=600", "update"); err != nil {
			return err
		}
		args := append([]string{"-o", "DPkg::Lock::Timeout=600", "install", "-y", "--no-install-recommends"}, missing...)
		return command(ctx, 20*time.Minute, "apt-get", args...)
	}
}

func Remove(pkgs ...string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		var present []string
		for _, p := range pkgs {
			if installed(ctx, p) {
				present = append(present, p)
			}
		}
		if len(present) == 0 {
			return nil
		}
		args := append([]string{"-o", "DPkg::Lock::Timeout=600", "remove", "-y"}, present...)
		return command(ctx, 10*time.Minute, "apt-get", args...)
	}
}

type File struct {
	Path    string
	Content string
	Mode    os.FileMode
}

func Files(after []string, files ...File) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		changed := false
		for _, f := range files {
			if cur, err := os.ReadFile(f.Path); err == nil && bytes.Equal(cur, []byte(f.Content)) {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
				return err
			}
			mode := f.Mode
			if mode == 0 {
				mode = 0o644
			}
			tmp := f.Path + ".blockhost-new"
			if err := os.WriteFile(tmp, []byte(f.Content), mode); err != nil {
				return err
			}
			if err := os.Rename(tmp, f.Path); err != nil {
				os.Remove(tmp)
				return err
			}
			changed = true
		}
		if !changed || len(after) == 0 {
			return nil
		}
		return command(ctx, 2*time.Minute, after[0], after[1:]...)
	}
}

func Commands(cmds ...[]string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		for _, c := range cmds {
			if err := command(ctx, 10*time.Minute, c[0], c[1:]...); err != nil {
				return err
			}
		}
		return nil
	}
}
