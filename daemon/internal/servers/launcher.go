package servers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"blockhost/daemon/internal/mcrun"
)

const (
	SystemDataDir = "/srv/blockhost"
	MCUser        = "blockhost-mc"
	unitTemplate  = "blockhost-mc@.service"
)

type launcher interface {
	mode() string
	socketPath(id string) string
	start(id string, spec mcrun.Spec) error
	kill(id string, runnerPid int) error
	prepare(dir string) error
	owner() (int, int)
	keepOnShutdown() bool
}

func unitName(id string) string { return "blockhost-mc@" + id + ".service" }

func newLauncher(dataDir string) (launcher, error) {
	if os.Geteuid() != 0 {
		sum := sha1.Sum([]byte(dataDir))
		dir := filepath.Join(os.TempDir(), fmt.Sprintf("blockhost-%d-%s", os.Getuid(), hex.EncodeToString(sum[:4])))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		return &procLauncher{runDir: filepath.Join(dataDir, "run"), sockDir: dir}, nil
	}
	if dataDir != SystemDataDir {
		return nil, fmt.Errorf("as root, the data directory must be %s so Minecraft can run in its systemd units", SystemDataDir)
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return nil, errors.New("running as root needs systemd")
	}
	found := false
	for _, d := range []string{"/usr/lib/systemd/system", "/lib/systemd/system", "/etc/systemd/system"} {
		if _, err := os.Stat(filepath.Join(d, unitTemplate)); err == nil {
			found = true
		}
	}
	if !found {
		return nil, errors.New(unitTemplate + " is not installed")
	}
	u, err := user.Lookup(MCUser)
	if err != nil {
		return nil, fmt.Errorf("the %s user does not exist", MCUser)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return &unitLauncher{uid: uid, gid: gid}, nil
}

func writeSpec(path string, spec mcrun.Spec) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

type procLauncher struct {
	runDir  string
	sockDir string
}

func (p *procLauncher) mode() string                { return "process" }
func (p *procLauncher) socketPath(id string) string { return filepath.Join(p.sockDir, id+".sock") }
func (p *procLauncher) prepare(string) error        { return nil }
func (p *procLauncher) owner() (int, int)           { return -1, -1 }
func (p *procLauncher) keepOnShutdown() bool        { return false }

func (p *procLauncher) start(id string, spec mcrun.Spec) error {
	specPath := filepath.Join(p.runDir, id+".json")
	if err := writeSpec(specPath, spec); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(p.runDir, id+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "mc-run", specPath)
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		logf.Close()
		return err
	}
	go func() {
		cmd.Wait()
		logf.Close()
	}()
	return nil
}

func (p *procLauncher) kill(id string, runnerPid int) error {
	if runnerPid <= 0 {
		return nil
	}
	return syscall.Kill(-runnerPid, syscall.SIGKILL)
}

type unitLauncher struct {
	uid, gid int
}

func (u *unitLauncher) mode() string { return "systemd" }
func (u *unitLauncher) socketPath(id string) string {
	return filepath.Join("/run/blockhost-mc", id, "console.sock")
}
func (u *unitLauncher) owner() (int, int)    { return u.uid, u.gid }
func (u *unitLauncher) keepOnShutdown() bool { return true }

func systemctl(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

func (u *unitLauncher) start(id string, spec mcrun.Spec) error {
	if err := writeSpec(filepath.Join("/run/blockhost/mc", id+".json"), spec); err != nil {
		return err
	}
	systemctl("reset-failed", unitName(id))
	if spec.MemoryMB > 0 {
		high := strconv.Itoa(spec.MemoryMB) + "M"
		max := strconv.Itoa(spec.MemoryMB+spec.MemoryMB/4) + "M"
		if err := systemctl("set-property", "--runtime", unitName(id), "MemoryHigh="+high, "MemoryMax="+max); err != nil {
			return fmt.Errorf("could not set the memory limit: %w", err)
		}
	}
	return systemctl("start", unitName(id))
}

func (u *unitLauncher) kill(id string, _ int) error {
	return systemctl("kill", "--signal=SIGKILL", unitName(id))
}

func (u *unitLauncher) prepare(dir string) error {
	return chownTree(dir, u.uid, u.gid)
}

func chownTree(dir string, uid, gid int) error {
	if uid < 0 {
		return nil
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if st, err := os.Lstat(p); err == nil {
			if s, ok := st.Sys().(*syscall.Stat_t); ok && int(s.Uid) == uid && int(s.Gid) == gid {
				return nil
			}
		}
		os.Lchown(p, uid, gid)
		return nil
	})
}
