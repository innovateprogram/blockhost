package servers

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"blockhost/daemon/internal/files"
	"blockhost/daemon/internal/jobs"
)

type Backup struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

var backupNameRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}_[0-9]{2}-[0-9]{2}-[0-9]{2}\.zip$`)

func (m *Manager) backupDir(id string) string {
	return filepath.Join(m.dataDir, "backups", id)
}

func (m *Manager) Backups(id string) ([]Backup, error) {
	if _, err := m.get(id); err != nil {
		return nil, err
	}
	return m.listBackups(id)
}

func (m *Manager) listBackups(id string) ([]Backup, error) {
	des, err := os.ReadDir(m.backupDir(id))
	if os.IsNotExist(err) {
		return []Backup{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Backup{}
	for _, de := range des {
		if !backupNameRe.MatchString(de.Name()) {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		out = append(out, Backup{Name: de.Name(), Size: info.Size(), Created: info.ModTime().UTC()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

func (m *Manager) BackupPath(id, name string) (string, error) {
	if _, err := m.get(id); err != nil {
		return "", err
	}
	if !backupNameRe.MatchString(name) {
		return "", ErrNotFound
	}
	p := filepath.Join(m.backupDir(id), name)
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotFound
	}
	return p, nil
}

func (m *Manager) DeleteBackup(id, name string) error {
	p, err := m.BackupPath(id, name)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

type BackupSchedule struct {
	Enabled       bool `json:"enabled"`
	IntervalHours int  `json:"intervalHours"`
	Keep          int  `json:"keep"`
}

func (m *Manager) SetSchedule(id string, s BackupSchedule) (BackupSchedule, error) {
	in, err := m.get(id)
	if err != nil {
		return s, err
	}
	if s.IntervalHours < 1 || s.IntervalHours > 24*30 {
		return s, badRequest("interval must be between 1 and 720 hours")
	}
	if s.Keep < 0 || s.Keep > 1000 {
		return s, badRequest("keep must be between 0 and 1000")
	}
	in.mu.Lock()
	in.cfg.BackupEnabled = s.Enabled
	in.cfg.BackupIntervalHours = s.IntervalHours
	in.cfg.BackupKeep = s.Keep
	cfg := in.cfg
	in.mu.Unlock()
	return s, m.store.SaveServer(cfg)
}

func (m *Manager) Schedule(id string) (BackupSchedule, error) {
	in, err := m.get(id)
	if err != nil {
		return BackupSchedule{}, err
	}
	cfg := in.Config()
	return scheduleOf(cfg.BackupEnabled, cfg.BackupIntervalHours, cfg.BackupKeep), nil
}

func scheduleOf(enabled bool, interval, keep int) BackupSchedule {
	if interval == 0 {
		interval = 24
	}
	return BackupSchedule{Enabled: enabled, IntervalHours: interval, Keep: keep}
}

func (in *Instance) worldDirs() []string {
	level := in.property("level-name", "world")
	var out []string
	for _, d := range []string{level, level + "_nether", level + "_the_end"} {
		if st, err := os.Stat(filepath.Join(in.dir, d)); err == nil && st.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

func (in *Instance) beginTask(task string) error {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.task != "" {
		return conflict("a %s is already running for this server", in.task)
	}
	in.task = task
	return nil
}

func (in *Instance) endTask() {
	in.mu.Lock()
	in.task = ""
	in.mu.Unlock()
}

func (m *Manager) StartBackup(id string) (*jobs.Job, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	in.mu.Lock()
	st := in.state
	in.mu.Unlock()
	if st == StateInstalling || st == StateInstallFailed {
		return nil, conflict("server is not installed")
	}
	if len(in.worldDirs()) == 0 {
		return nil, conflict("there is no world to back up yet; start the server once first")
	}
	if err := in.beginTask("backup"); err != nil {
		return nil, err
	}
	return m.jobs.Start("backup", id, "Backup of "+in.Config().Name, func(j *jobs.Job) error {
		defer in.endTask()
		if err := m.runBackup(in, j.Log); err != nil {
			m.backupFailed(in, err)
			return err
		}
		if m.AfterBackup != nil {
			if list, err := m.listBackups(id); err == nil && len(list) > 0 {
				cfg := in.Config()
				if err := m.AfterBackup(m.ctx, cfg.ID, cfg.Name, filepath.Join(m.backupDir(cfg.ID), list[0].Name), j.Log); err != nil {
					m.backupFailed(in, fmt.Errorf("the backup was made, but copying it failed: %w", err))
				}
			}
		}
		return nil
	}), nil
}

func (m *Manager) runBackup(in *Instance, log func(string)) error {
	cfg := in.Config()
	in.mu.Lock()
	live := in.live()
	in.mu.Unlock()
	if live {
		log("Pausing world saving...")
		ch, cancel := in.console.Watch()
		in.sendQuiet("save-off")
		in.sendQuiet("save-all flush")
		if !waitLine(ch, 60*time.Second, "Saved the") {
			log("The server did not confirm the save within 60 seconds, continuing anyway.")
		}
		cancel()
		defer func() {
			in.sendQuiet("save-on")
			log("World saving resumed.")
		}()
	}
	dir := m.backupDir(cfg.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	name := time.Now().Format("2006-01-02_15-04-05") + ".zip"
	tmp, err := os.CreateTemp(dir, ".backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	worlds := in.worldDirs()
	log("Archiving " + strings.Join(worlds, ", ") + "...")
	zw := zip.NewWriter(tmp)
	for _, w := range worlds {
		if err := addDir(zw, filepath.Join(in.dir, w), w); err != nil {
			zw.Close()
			tmp.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
		log(fmt.Sprintf("Saved %s (%.1f MB).", name, float64(st.Size())/1e6))
	}
	in.logf("Backup %s created.", name)
	return m.applyRetention(cfg.ID, cfg.BackupKeep, log)
}

func addDir(zw *zip.Writer, dir, prefix string) error {
	return files.AddDir(zw, dir, prefix, func(rel string, d fs.DirEntry) bool {
		return path.Base(rel) != "session.lock"
	})
}

func (m *Manager) applyRetention(id string, keep int, log func(string)) error {
	if keep <= 0 {
		return nil
	}
	all, err := m.listBackups(id)
	if err != nil {
		return err
	}
	for _, b := range all[min(keep, len(all)):] {
		if err := os.Remove(filepath.Join(m.backupDir(id), b.Name)); err == nil {
			log("Removed old backup " + b.Name)
		}
	}
	return nil
}

func waitLine(ch chan Event, timeout time.Duration, contains string) bool {
	t := time.After(timeout)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return false
			}
			if e.Type == "line" && strings.Contains(e.Data, contains) {
				return true
			}
		case <-t:
			return false
		}
	}
}

func (m *Manager) StartRestore(id, name string) (*jobs.Job, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	p, err := m.BackupPath(id, name)
	if err != nil {
		return nil, err
	}
	in.mu.Lock()
	st := in.state
	in.mu.Unlock()
	if st != StateStopped && st != StateCrashed {
		return nil, conflict("stop the server before restoring a backup")
	}
	if err := in.beginTask("restore"); err != nil {
		return nil, err
	}
	return m.jobs.Start("restore", id, "Restore "+name, func(j *jobs.Job) error {
		defer in.endTask()
		return restore(in, p, j.Log)
	}), nil
}

func restore(in *Instance, archive string, log func(string)) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	tops := map[string]bool{}
	for _, f := range zr.File {
		top, _, _ := strings.Cut(files.Clean(f.Name), "/")
		if top != "" {
			tops[top] = true
		}
	}
	zr.Close()
	if len(tops) == 0 {
		return errors.New("backup is empty")
	}
	root, err := files.New(in.dir)
	if err != nil {
		return err
	}
	stamp := time.Now().Format("20060102150405")
	staging := ".bh-restore-" + stamp
	defer os.RemoveAll(filepath.Join(in.dir, staging))
	log("Extracting backup...")
	n, err := root.ExtractFile(archive, staging, log)
	if err != nil {
		return err
	}
	log(fmt.Sprintf("Extracted %d files.", n))
	var swapped []string
	for top := range tops {
		dst := filepath.Join(in.dir, top)
		old := filepath.Join(in.dir, ".bh-old-"+stamp+"-"+top)
		if _, err := os.Lstat(dst); err == nil {
			if err := os.Rename(dst, old); err != nil {
				return err
			}
			swapped = append(swapped, old)
		}
		if err := os.Rename(filepath.Join(in.dir, staging, top), dst); err != nil {
			if _, e := os.Lstat(old); e == nil {
				os.Rename(old, dst)
			}
			return err
		}
		log("Restored " + top)
	}
	for _, old := range swapped {
		os.RemoveAll(old)
	}
	in.logf("Restored backup %s.", filepath.Base(archive))
	return nil
}

func (m *Manager) runScheduler(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		for _, in := range m.all() {
			cfg := in.Config()
			if !cfg.BackupEnabled || !cfg.Installed {
				continue
			}
			interval := time.Duration(scheduleOf(true, cfg.BackupIntervalHours, 0).IntervalHours) * time.Hour
			list, err := m.listBackups(cfg.ID)
			if err != nil {
				continue
			}
			if len(list) > 0 && time.Since(list[0].Created) < interval {
				continue
			}
			if len(in.worldDirs()) == 0 {
				continue
			}
			if _, err := m.StartBackup(cfg.ID); err == nil {
				in.logf("Scheduled backup started.")
			}
		}
	}
}
