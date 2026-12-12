package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"blockhost/daemon/internal/servers"
)

func TestTerminalWelcome(t *testing.T) {
	last := &lastLogin{At: time.Date(2026, 12, 11, 22, 1, 13, 0, time.Local), From: "192.168.1.5"}
	s := terminalWelcome("0.5.0", []servers.View{{State: servers.StateRunning}, {State: servers.StateStopped}}, last)
	t.Log("\n" + strings.ReplaceAll(s, "\r\n", "\n"))
	for _, want := range []string{"Welcome to BlockHost OS 0.5.0", "System load:", "Minecraft servers: 1 running, 1 stopped", "Last login: Fri Dec 11 22:01:13 2026 from 192.168.1.5"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(strings.ReplaceAll(s, "\r\n", ""), "\n") {
		t.Error("bare newline")
	}
}

func TestShellArgsAndLastLogin(t *testing.T) {
	dir := t.TempDir()
	args := shellArgs("/bin/bash", dir)
	if len(args) != 3 || args[0] != "--rcfile" {
		t.Fatalf("args %v", args)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "terminal-bashrc")); string(b) != bashRC {
		t.Fatal("rc not written")
	}
	if a := shellArgs("/bin/sh", dir); len(a) != 1 || a[0] != "-l" {
		t.Fatalf("sh args %v", a)
	}
	if swapLastLogin(dir, "1.2.3.4") != nil {
		t.Fatal("first login has a previous one")
	}
	if l := swapLastLogin(dir, "5.6.7.8"); l == nil || l.From != "1.2.3.4" {
		t.Fatalf("last %+v", l)
	}
}
