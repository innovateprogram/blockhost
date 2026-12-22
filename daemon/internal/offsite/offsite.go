package offsite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Config struct {
	Kind     string `json:"kind"`
	Device   string `json:"device,omitempty"`
	Share    string `json:"share,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Keep     int    `json:"keep"`
}

type Status struct {
	Kind        string    `json:"kind"`
	Device      string    `json:"device,omitempty"`
	Share       string    `json:"share,omitempty"`
	Username    string    `json:"username,omitempty"`
	HasPassword bool      `json:"hasPassword"`
	Keep        int       `json:"keep"`
	Busy        bool      `json:"busy"`
	LastCopy    time.Time `json:"lastCopy,omitzero"`
	LastFile    string    `json:"lastFile,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
	ErrorAt     time.Time `json:"errorAt,omitzero"`
}

type Drive struct {
	UUID   string `json:"uuid"`
	Label  string `json:"label"`
	Size   int64  `json:"size"`
	FSType string `json:"fstype"`
	Model  string `json:"model"`
	Name   string `json:"name"`
}

type TestResult struct {
	Free  int64  `json:"free"`
	Total int64  `json:"total"`
	Where string `json:"where"`
}

type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

type Service struct {
	path     string
	MountDir string
	Mount    func(ctx context.Context, c Config, dir string) error
	Unmount  func(dir string) error

	mu     sync.Mutex
	copyMu sync.Mutex
	cfg    Config
	state  Status
}

type saved struct {
	Config
	LastCopy  time.Time `json:"lastCopy,omitzero"`
	LastFile  string    `json:"lastFile,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	ErrorAt   time.Time `json:"errorAt,omitzero"`
}

func New(dataDir string) *Service {
	s := &Service{path: filepath.Join(dataDir, "offsite.json"), MountDir: "/run/blockhost/offsite", Mount: mount, Unmount: unmount}
	var sv saved
	if b, err := os.ReadFile(s.path); err == nil && json.Unmarshal(b, &sv) == nil {
		s.cfg = sv.Config
		s.state = Status{LastCopy: sv.LastCopy, LastFile: sv.LastFile, LastError: sv.LastError, ErrorAt: sv.ErrorAt}
	}
	if s.cfg.Kind == "" {
		s.cfg.Kind = "off"
	}
	return s
}

func (s *Service) saveLocked() error {
	sv := saved{Config: s.cfg, LastCopy: s.state.LastCopy, LastFile: s.state.LastFile, LastError: s.state.LastError, ErrorAt: s.state.ErrorAt}
	b, err := json.MarshalIndent(sv, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state
	st.Kind, st.Device, st.Share, st.Username, st.Keep = s.cfg.Kind, s.cfg.Device, s.cfg.Share, s.cfg.Username, s.cfg.Keep
	st.HasPassword = s.cfg.Password != ""
	return st
}

var uuidRe = regexp.MustCompile(`^[A-Za-z0-9-]{4,64}$`)

func normalizeShare(v string) string {
	v = strings.TrimSpace(strings.ReplaceAll(v, `\`, "/"))
	v = strings.TrimPrefix(v, "smb:")
	v = "//" + strings.TrimLeft(v, "/")
	return strings.TrimRight(v, "/")
}

func validate(c *Config) error {
	if c.Keep < 0 || c.Keep > 1000 {
		return &ValidationError{"keep must be between 0 and 1000"}
	}
	switch c.Kind {
	case "off":
		return nil
	case "usb":
		if !uuidRe.MatchString(c.Device) {
			return &ValidationError{"choose a USB drive"}
		}
	case "share":
		c.Share = normalizeShare(c.Share)
		parts := strings.Split(strings.TrimPrefix(c.Share, "//"), "/")
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return &ValidationError{`enter the share as \\PC-NAME\Folder`}
		}
		if strings.ContainsAny(c.Share, ",\n\r\"'") || strings.ContainsAny(c.Username, ",\n\r") || strings.ContainsAny(c.Password, "\n\r") {
			return &ValidationError{"the share, user name or password contains a character that is not allowed"}
		}
	default:
		return &ValidationError{"unknown destination"}
	}
	return nil
}

func (s *Service) Set(c Config) (Status, error) {
	s.mu.Lock()
	if c.Kind == "" {
		c.Kind = "off"
	}
	if c.Kind == "share" && c.Password == "" && s.cfg.Kind == "share" && normalizeShare(c.Share) == s.cfg.Share && c.Username == s.cfg.Username {
		c.Password = s.cfg.Password
	}
	if c.Kind != "share" {
		c.Share, c.Username, c.Password = "", "", ""
	}
	if c.Kind != "usb" {
		c.Device = ""
	}
	if err := validate(&c); err != nil {
		s.mu.Unlock()
		return Status{}, err
	}
	if c != s.cfg {
		s.state.LastError, s.state.ErrorAt = "", time.Time{}
	}
	s.cfg = c
	err := s.saveLocked()
	s.mu.Unlock()
	return s.Status(), err
}

func (s *Service) config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *Service) Enabled() bool { return s.config().Kind != "off" }

func (s *Service) withMount(ctx context.Context, c Config, fn func(root string) error) error {
	s.copyMu.Lock()
	defer s.copyMu.Unlock()
	s.mu.Lock()
	s.state.Busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.state.Busy = false
		s.mu.Unlock()
	}()
	if err := os.MkdirAll(s.MountDir, 0o700); err != nil {
		return err
	}
	if err := s.Mount(ctx, c, s.MountDir); err != nil {
		return err
	}
	defer s.Unmount(s.MountDir)
	return fn(s.MountDir)
}

func (s *Service) Test(ctx context.Context) (TestResult, error) {
	c := s.config()
	if c.Kind == "off" {
		return TestResult{}, &ValidationError{"choose a destination first"}
	}
	var res TestResult
	err := s.withMount(ctx, c, func(root string) error {
		dir := filepath.Join(root, "BlockHost")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("could not create a folder there: %w", err)
		}
		p := filepath.Join(dir, ".blockhost-test")
		if err := os.WriteFile(p, []byte("ok"), 0o644); err != nil {
			return fmt.Errorf("could not write there: %w", err)
		}
		os.Remove(p)
		var st syscall.Statfs_t
		if syscall.Statfs(dir, &st) == nil {
			res.Free = int64(st.Bavail) * int64(st.Bsize)
			res.Total = int64(st.Blocks) * int64(st.Bsize)
		}
		res.Where = where(c)
		return nil
	})
	return res, err
}

func where(c Config) string {
	if c.Kind == "share" {
		return strings.ReplaceAll(c.Share, "/", `\`) + `\BlockHost`
	}
	return "BlockHost folder on the USB drive"
}

var safeName = regexp.MustCompile(`[^A-Za-z0-9 ._-]+`)

func folderName(name, id string) string {
	n := strings.TrimSpace(safeName.ReplaceAllString(name, ""))
	if n == "" {
		n = "server"
	}
	if len(id) > 8 {
		id = id[:8]
	}
	return n + " (" + id + ")"
}

var backupRe = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}_[0-9]{2}-[0-9]{2}-[0-9]{2}\.zip$`)

func (s *Service) Copy(ctx context.Context, serverID, serverName, file string, log func(string)) error {
	c := s.config()
	if c.Kind == "off" {
		return nil
	}
	if c.Kind == "share" {
		log("Copying the backup to " + strings.ReplaceAll(c.Share, "/", `\`) + "...")
	} else {
		log("Copying the backup to the USB drive...")
	}
	base := filepath.Base(file)
	err := s.withMount(ctx, c, func(root string) error {
		dir := filepath.Join(root, "BlockHost", folderName(serverName, serverID))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := copyFile(ctx, file, filepath.Join(dir, base)); err != nil {
			return err
		}
		if c.Keep > 0 {
			prune(dir, c.Keep, log)
		}
		return nil
	})
	s.mu.Lock()
	if err != nil {
		s.state.LastError, s.state.ErrorAt = err.Error(), time.Now()
		log("Could not copy the backup: " + err.Error() + ". The backup on this server is fine.")
	} else {
		s.state.LastCopy, s.state.LastFile, s.state.LastError, s.state.ErrorAt = time.Now(), base, "", time.Time{}
		log("Copied.")
	}
	s.saveLocked()
	s.mu.Unlock()
	return err
}

func copyFile(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := filepath.Join(filepath.Dir(dst), ".partial-"+filepath.Base(dst))
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, readerCtx{ctx, in})
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

type readerCtx struct {
	ctx context.Context
	r   io.Reader
}

func (r readerCtx) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func prune(dir string, keep int, log func(string)) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && backupRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, n := range names[min(keep, len(names)):] {
		if os.Remove(filepath.Join(dir, n)) == nil {
			log("Removed the old copy " + n)
		}
	}
}

func run(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

func mount(ctx context.Context, c Config, dir string) error {
	unmount(dir)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch c.Kind {
	case "usb":
		dev, fstype, err := findUUID(ctx, c.Device)
		if err != nil {
			return err
		}
		args := []string{dev, dir}
		switch fstype {
		case "ntfs":
			args = append([]string{"-t", "ntfs3"}, args...)
		case "vfat", "exfat":
			args = append([]string{"-o", "utf8"}, args...)
		}
		if err := run(ctx, "mount", args...); err != nil {
			return fmt.Errorf("could not open the USB drive: %w", err)
		}
		return nil
	case "share":
		if err := ensureCIFS(); err != nil {
			return err
		}
		cred := filepath.Join(filepath.Dir(dir), "offsite.cred")
		body := "username=" + c.Username + "\npassword=" + c.Password + "\n"
		if c.Username == "" {
			body = "username=guest\npassword=\n"
		}
		if err := os.WriteFile(cred, []byte(body), 0o600); err != nil {
			return err
		}
		defer os.Remove(cred)
		err := run(ctx, "mount", "-t", "cifs", c.Share, dir, "-o", "credentials="+cred+",iocharset=utf8,file_mode=0644,dir_mode=0755,noperm")
		if err != nil {
			return fmt.Errorf("could not open the shared folder: %s", explainCIFS(err.Error()))
		}
		return nil
	}
	return errors.New("no destination")
}

func ensureCIFS() error {
	if _, err := exec.LookPath("mount.cifs"); err == nil {
		return nil
	}
	for _, p := range []string{"/sbin/mount.cifs", "/usr/sbin/mount.cifs"} {
		if _, err := os.Stat(p); err == nil {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "apt-get", "install", "-y", "--no-install-recommends", "cifs-utils")
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	if out, err := cmd.CombinedOutput(); err != nil {
		tail := strings.TrimSpace(string(out))
		if i := strings.LastIndex(tail, "\n"); i >= 0 {
			tail = tail[i+1:]
		}
		return fmt.Errorf("could not install cifs-utils, which is needed for shared folders: %s", tail)
	}
	return nil
}

func explainCIFS(msg string) string {
	switch {
	case strings.Contains(msg, "Permission denied") || strings.Contains(msg, "error(13)"):
		return "the PC refused the user name or password"
	case strings.Contains(msg, "No such file") || strings.Contains(msg, "error(2)"):
		return "the PC has no shared folder with that name"
	case strings.Contains(msg, "could not resolve") || strings.Contains(msg, "resolve address"):
		return "the PC name was not found; try its IP address instead, like \\\\192.168.0.20\\Backups"
	case strings.Contains(msg, "Host is down") || strings.Contains(msg, "error(112)") || strings.Contains(msg, "timed out"):
		return "the PC did not answer; check it is on and file sharing is turned on"
	case strings.Contains(msg, "wrong fs type") || strings.Contains(msg, "helper program"):
		return "this BlockHost OS is missing cifs-utils; update BlockHost OS"
	}
	return msg
}

func unmount(dir string) error {
	if err := exec.Command("umount", dir).Run(); err != nil {
		return exec.Command("umount", "-l", dir).Run()
	}
	return nil
}

type lsblkDev struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	UUID        string     `json:"uuid"`
	Label       string     `json:"label"`
	Size        int64      `json:"size"`
	FSType      string     `json:"fstype"`
	Tran        string     `json:"tran"`
	RM          bool       `json:"rm"`
	Type        string     `json:"type"`
	Model       string     `json:"model"`
	Mountpoints []string   `json:"mountpoints"`
	Children    []lsblkDev `json:"children"`
}

func lsblk(ctx context.Context) ([]lsblkDev, error) {
	out, err := exec.CommandContext(ctx, "lsblk", "-J", "-b", "-o", "NAME,PATH,UUID,LABEL,SIZE,FSTYPE,TRAN,RM,TYPE,MODEL,MOUNTPOINTS").Output()
	if err != nil {
		return nil, err
	}
	return parseLsblk(out)
}

func parseLsblk(b []byte) ([]lsblkDev, error) {
	var res struct {
		Blockdevices []lsblkDev `json:"blockdevices"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, err
	}
	return res.Blockdevices, nil
}

var systemMounts = []string{"/", "/boot", "/boot/efi", "/srv", "/srv/blockhost", "/run/live/medium", "/usr", "/var", "[SWAP]"}

func usesSystem(d lsblkDev) bool {
	for _, m := range d.Mountpoints {
		for _, s := range systemMounts {
			if m == s {
				return true
			}
		}
	}
	for _, c := range d.Children {
		if usesSystem(c) {
			return true
		}
	}
	return false
}

var supported = map[string]bool{"vfat": true, "exfat": true, "ntfs": true, "ext4": true, "ext3": true, "ext2": true, "btrfs": true, "xfs": true}

func drivesFrom(devs []lsblkDev) []Drive {
	var out []Drive
	for _, d := range devs {
		if d.Type != "disk" || (d.Tran != "usb" && !d.RM) || usesSystem(d) {
			continue
		}
		parts := d.Children
		if len(parts) == 0 {
			parts = []lsblkDev{d}
		}
		for _, p := range parts {
			if p.UUID == "" || !supported[p.FSType] {
				continue
			}
			out = append(out, Drive{UUID: p.UUID, Label: p.Label, Size: p.Size, FSType: p.FSType, Model: strings.TrimSpace(d.Model), Name: p.Name})
		}
	}
	return out
}

func Drives(ctx context.Context) []Drive {
	devs, err := lsblk(ctx)
	if err != nil {
		return []Drive{}
	}
	d := drivesFrom(devs)
	if d == nil {
		d = []Drive{}
	}
	return d
}

func findUUID(ctx context.Context, uuid string) (string, string, error) {
	devs, err := lsblk(ctx)
	if err != nil {
		return "", "", err
	}
	for _, d := range drivesFrom(devs) {
		if d.UUID == uuid {
			return "/dev/" + d.Name, d.FSType, nil
		}
	}
	return "", "", errors.New("the USB drive is not plugged in")
}
