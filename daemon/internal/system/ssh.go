package system

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	sshConf        = "/etc/ssh/sshd_config.d/blockhost.conf"
	DefaultSSHPort = 22
)

func SSHPort() int {
	b, err := os.ReadFile(sshConf)
	if err != nil {
		return DefaultSSHPort
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.EqualFold(f[0], "Port") {
			if p, err := strconv.Atoi(f[1]); err == nil && p > 0 && p < 65536 {
				return p
			}
		}
	}
	return DefaultSSHPort
}

func ValidSSHPort(port int, reserved map[int]bool) error {
	if port < 1 || port > 65535 {
		return &Error{Msg: "the SSH port must be between 1 and 65535"}
	}
	if port == 80 || port == 443 || port == 53 || port == 445 || port == 139 || port == 5353 {
		return &Error{Msg: fmt.Sprintf("port %d is used by BlockHost OS", port)}
	}
	if reserved[port] {
		return &Error{Msg: fmt.Sprintf("port %d is used by a Minecraft server", port)}
	}
	return nil
}

func tcpPortFree(port int) bool {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

func hasHostKeys() bool {
	m, _ := filepath.Glob("/etc/ssh/ssh_host_*_key")
	return len(m) > 0
}

func SetSSH(ctx context.Context, on bool, port int, reserved map[int]bool) error {
	if err := needRoot(); err != nil {
		return err
	}
	if !unitExists(SSHUnit) {
		return &Error{Msg: "OpenSSH server is not installed"}
	}
	if port == 0 {
		port = SSHPort()
	}
	if err := ValidSSHPort(port, reserved); err != nil {
		return err
	}
	running := ServiceState(ctx, SSHUnit).Enabled
	if on && !(running && port == SSHPort()) && !tcpPortFree(port) {
		return &Error{Msg: fmt.Sprintf("port %d is already in use by another program", port)}
	}
	if err := os.MkdirAll(filepath.Dir(sshConf), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(sshConf, []byte(fmt.Sprintf("Port %d\n", port)), 0o644); err != nil {
		return err
	}
	if !on {
		_, err := run(ctx, "systemctl", "disable", "--now", SSHUnit+".service")
		return err
	}
	if !hasHostKeys() {
		if _, err := run(ctx, "ssh-keygen", "-A"); err != nil {
			return err
		}
	}
	if _, err := run(ctx, "sshd", "-t"); err != nil {
		return err
	}
	run(ctx, "systemctl", "disable", "--now", SSHUnit+".socket")
	if _, err := run(ctx, "systemctl", "enable", SSHUnit+".service"); err != nil {
		return err
	}
	if _, err := run(ctx, "systemctl", "restart", SSHUnit+".service"); err != nil {
		return &Error{Msg: "SSH did not start: " + unitLog(ctx, SSHUnit, 6)}
	}
	return nil
}

func unitLog(ctx context.Context, unit string, lines int) string {
	out, _ := run(ctx, "journalctl", "-b", "-u", unit, "-n", strconv.Itoa(lines), "-o", "cat", "--no-pager")
	out = strings.TrimSpace(out)
	if out == "" {
		return "no log lines"
	}
	return out
}
