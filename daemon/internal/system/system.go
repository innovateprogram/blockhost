package system

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var ErrNotRoot = errors.New("this needs the daemon to run as root, as it does on BlockHost OS")

type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func IsRoot() bool { return os.Geteuid() == 0 }

func HasSystemd() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return "", &Error{Msg: fmt.Sprintf("%s: %s", name, msg)}
	}
	return strings.TrimSpace(string(out)), nil
}

func needRoot() error {
	if !IsRoot() {
		return ErrNotRoot
	}
	if !HasSystemd() {
		return &Error{Msg: "systemd is not running on this machine"}
	}
	return nil
}

func Hostname() string {
	h, _ := os.Hostname()
	return h
}

var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func ValidHostname(h string) bool {
	return hostnameRe.MatchString(h)
}

func SetHostname(ctx context.Context, h string) error {
	h = strings.ToLower(strings.TrimSpace(h))
	if !ValidHostname(h) {
		return &Error{Msg: "hostname may only use a-z, 0-9 and dashes, up to 63 characters"}
	}
	if err := needRoot(); err != nil {
		return err
	}
	if _, err := run(ctx, "hostnamectl", "set-hostname", h); err != nil {
		return err
	}
	updateHosts(h)
	if _, err := exec.LookPath("avahi-set-host-name"); err == nil {
		run(ctx, "avahi-set-host-name", h)
	}
	return nil
}

func updateHosts(h string) {
	b, err := os.ReadFile("/etc/hosts")
	if err != nil {
		return
	}
	lines := strings.Split(string(b), "\n")
	found := false
	for i, l := range lines {
		if strings.HasPrefix(l, "127.0.1.1") {
			lines[i] = "127.0.1.1\t" + h
			found = true
		}
	}
	if !found {
		lines = append([]string{"127.0.1.1\t" + h}, lines...)
	}
	os.WriteFile("/etc/hosts", []byte(strings.Join(lines, "\n")), 0o644)
}

func Timezone(ctx context.Context) string {
	if HasSystemd() {
		if tz, err := run(ctx, "timedatectl", "show", "-p", "Timezone", "--value"); err == nil && tz != "" {
			return tz
		}
	}
	if l, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(l, "zoneinfo/"); i >= 0 {
			return l[i+len("zoneinfo/"):]
		}
	}
	if b, err := os.ReadFile("/etc/timezone"); err == nil {
		return strings.TrimSpace(string(b))
	}
	return "UTC"
}

var tzRe = regexp.MustCompile(`^(Africa|America|Antarctica|Arctic|Asia|Atlantic|Australia|Europe|Indian|Pacific)/[A-Za-z0-9_+\-/]+$|^UTC$`)

func Timezones() []string {
	root := "/usr/share/zoneinfo"
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if strings.HasPrefix(rel, "posix/") || strings.HasPrefix(rel, "right/") {
			return nil
		}
		if tzRe.MatchString(rel) {
			out = append(out, rel)
		}
		return nil
	})
	if len(out) == 0 {
		out = []string{"UTC"}
	}
	sort.Strings(out)
	return out
}

func ValidTimezone(tz string) bool {
	if !tzRe.MatchString(tz) || strings.Contains(tz, "..") {
		return false
	}
	_, err := os.Stat(filepath.Join("/usr/share/zoneinfo", tz))
	return err == nil
}

func SetTimezone(ctx context.Context, tz string) error {
	if !ValidTimezone(tz) {
		return &Error{Msg: "unknown timezone"}
	}
	if err := needRoot(); err != nil {
		return err
	}
	_, err := run(ctx, "timedatectl", "set-timezone", tz)
	return err
}

type Service struct {
	Available bool `json:"available"`
	Enabled   bool `json:"enabled"`
}

func unitExists(unit string) bool {
	for _, d := range []string{"/lib/systemd/system", "/usr/lib/systemd/system", "/etc/systemd/system"} {
		if _, err := os.Stat(filepath.Join(d, unit+".service")); err == nil {
			return true
		}
	}
	return false
}

func ServiceState(ctx context.Context, unit string) Service {
	s := Service{Available: HasSystemd() && unitExists(unit)}
	if s.Available {
		out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
		s.Enabled = strings.TrimSpace(string(out)) == "active"
	}
	return s
}

func SetService(ctx context.Context, unit string, on bool) error {
	if err := needRoot(); err != nil {
		return err
	}
	if !unitExists(unit) {
		return &Error{Msg: unit + " is not installed"}
	}
	if on {
		_, err := run(ctx, "systemctl", "enable", "--now", unit)
		return err
	}
	_, err := run(ctx, "systemctl", "disable", "--now", unit)
	return err
}

const (
	SSHUnit      = "ssh"
	SambaUnit    = "smbd"
	SambaUser    = "blockhost"
	sambaConf    = "/etc/samba/smb.conf"
	sambaShare   = "/etc/samba/blockhost.conf"
	sambaInclude = "include = " + sambaShare
)

func EnableSamba(ctx context.Context, serversDir, password string) error {
	if err := needRoot(); err != nil {
		return err
	}
	if !unitExists(SambaUnit) {
		return &Error{Msg: "Samba is not installed"}
	}
	if _, err := exec.LookPath("smbpasswd"); err != nil {
		return &Error{Msg: "smbpasswd is not installed"}
	}
	if _, err := run(ctx, "id", SambaUser); err != nil {
		return &Error{Msg: "the " + SambaUser + " system user does not exist"}
	}
	owner := SambaUser
	if _, err := run(ctx, "id", "blockhost-mc"); err == nil {
		owner = "blockhost-mc"
	}
	share := fmt.Sprintf("[minecraft]\n   path = %s\n   browseable = yes\n   read only = no\n   valid users = %s\n   force user = %s\n   force group = %s\n   create mask = 0644\n   directory mask = 0755\n", serversDir, SambaUser, owner, owner)
	if err := os.WriteFile(sambaShare, []byte(share), 0o644); err != nil {
		return err
	}
	conf, err := os.ReadFile(sambaConf)
	if err != nil {
		return err
	}
	if !bytes.Contains(conf, []byte(sambaInclude)) {
		f, err := os.OpenFile(sambaConf, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = f.WriteString("\n" + sambaInclude + "\n")
		f.Close()
		if err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "smbpasswd", "-a", "-s", SambaUser)
	cmd.Stdin = strings.NewReader(password + "\n" + password + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return &Error{Msg: "smbpasswd: " + strings.TrimSpace(string(out))}
	}
	if err := SetService(ctx, SambaUnit, true); err != nil {
		return err
	}
	_, err = run(ctx, "systemctl", "reload-or-restart", SambaUnit)
	return err
}

func DisableSamba(ctx context.Context) error {
	return SetService(ctx, SambaUnit, false)
}

func Power(ctx context.Context, action string) error {
	if err := needRoot(); err != nil {
		return err
	}
	switch action {
	case "reboot":
		_, err := run(ctx, "systemctl", "reboot")
		return err
	case "shutdown":
		_, err := run(ctx, "systemctl", "poweroff")
		return err
	}
	return &Error{Msg: "unknown power action"}
}

func Upgrade(ctx context.Context, log func(string)) error {
	if err := needRoot(); err != nil {
		return err
	}
	env := append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none")
	steps := [][]string{
		{"apt-get", "update"},
		{"apt-get", "-y", "-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", "full-upgrade"},
		{"apt-get", "-y", "autoremove", "--purge"},
		{"apt-get", "clean"},
	}
	for _, s := range steps {
		log("$ " + strings.Join(s, " "))
		cmd := exec.CommandContext(ctx, s[0], s[1:]...)
		cmd.Env = env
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
				log(sc.Text())
			}
			close(done)
		}()
		err := cmd.Wait()
		pw.Close()
		<-done
		if err != nil {
			return fmt.Errorf("%s failed: %w", s[0], err)
		}
	}
	if _, err := os.Stat("/var/run/reboot-required"); err == nil {
		log("A reboot is required to finish the update.")
	}
	return nil
}

func RebootRequired() bool {
	_, err := os.Stat("/var/run/reboot-required")
	return err == nil
}

const AdminUser = "blockhost"

func SyncPassword(ctx context.Context, password string) error {
	if !IsRoot() {
		return nil
	}
	if _, err := run(ctx, "id", AdminUser); err != nil {
		return nil
	}
	cmd := exec.CommandContext(ctx, "chpasswd")
	cmd.Stdin = strings.NewReader(AdminUser + ":" + password + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return &Error{Msg: "chpasswd: " + strings.TrimSpace(string(out))}
	}
	if _, err := exec.LookPath("pdbedit"); err == nil {
		if _, err := run(ctx, "pdbedit", "-u", SambaUser); err == nil {
			sp := exec.CommandContext(ctx, "smbpasswd", "-s", SambaUser)
			sp.Stdin = strings.NewReader(password + "\n" + password + "\n")
			if out, err := sp.CombinedOutput(); err != nil {
				return &Error{Msg: "smbpasswd: " + strings.TrimSpace(string(out))}
			}
		}
	}
	return nil
}

const issueFile = "/run/issue.d/50-blockhost.issue"

func WriteIssue(setupCode string, browser bool) {
	if !IsRoot() {
		return
	}
	var b strings.Builder
	b.WriteString("  Connect with the BlockHost app:  \\4\n")
	if browser {
		b.WriteString("  Or open in a browser:  https://\\4\n")
	}
	b.WriteString("  User name for this console and SSH:  " + AdminUser + "\n\n")
	if setupCode != "" {
		b.WriteString("  Setup code:  " + setupCode + "\n")
		b.WriteString("  Enter it in the BlockHost app; the password you choose there\n")
		b.WriteString("  is also the password for this console.\n\n")
	}
	if err := os.MkdirAll(filepath.Dir(issueFile), 0o755); err != nil {
		return
	}
	if err := os.WriteFile(issueFile, []byte(b.String()), 0o644); err != nil {
		return
	}
	exec.Command("agetty", "--reload").Run()
}

const displayFile = "/etc/blockhost/display"

func DisplayMode() string {
	b, err := os.ReadFile(displayFile)
	if err != nil {
		return "headless"
	}
	if strings.TrimSpace(string(b)) == "screen" {
		return "screen"
	}
	return "headless"
}

const UIUnit = "blockhost-ui"

type ScreenStatus struct {
	State string `json:"state"`
	Log   string `json:"log"`
}

func Screen(ctx context.Context) ScreenStatus {
	if !IsRoot() || !HasSystemd() || !unitExists(UIUnit) {
		return ScreenStatus{State: "unknown"}
	}
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", UIUnit).Output()
	st := ScreenStatus{State: strings.TrimSpace(string(out))}
	if st.State != "active" {
		st.Log = unitLog(ctx, UIUnit, 12)
	}
	return st
}

func SetDisplayMode(ctx context.Context, mode string) error {
	if err := needRoot(); err != nil {
		return err
	}
	if mode != "screen" && mode != "headless" {
		return &Error{Msg: "display mode must be screen or headless"}
	}
	if err := os.MkdirAll(filepath.Dir(displayFile), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(displayFile, []byte(mode+"\n"), 0o644); err != nil {
		return err
	}
	if !unitExists(UIUnit) {
		return nil
	}
	if mode == "screen" {
		run(ctx, "systemctl", "reset-failed", UIUnit+".service")
		_, err := run(ctx, "systemctl", "enable", "--now", UIUnit+".service")
		return err
	}
	if _, err := run(ctx, "systemctl", "disable", "--now", UIUnit+".service"); err != nil {
		return err
	}
	_, err := run(ctx, "systemctl", "--no-block", "start", "getty@tty1.service")
	return err
}

func RestartUIIfRunning(ctx context.Context, log func(string)) {
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", UIUnit).Output()
	if strings.TrimSpace(string(out)) != "active" {
		return
	}
	if _, err := run(ctx, "systemctl", "--no-block", "restart", UIUnit+".service"); err != nil {
		log("Could not restart the screen app: " + err.Error())
		return
	}
	log("Restarted the screen app.")
}

func RestartDaemon() {
	exec.Command("systemctl", "--no-block", "restart", "blockhostd.service").Run()
}
