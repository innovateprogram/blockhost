package api

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"blockhost/daemon/internal/servers"
)

const bashRC = `[ -f /etc/profile ] && . /etc/profile
[ -f ~/.bashrc ] && . ~/.bashrc
if [ -x /usr/bin/dircolors ]; then eval "$(dircolors -b)"; fi
PS1='\[\e]0;\u@\h: \w\a\]${debian_chroot:+($debian_chroot)}\[\033[01;32m\]\u@\h\[\033[00m\]:\[\033[01;34m\]\w\[\033[00m\]\$ '
alias ls='ls --color=auto'
alias grep='grep --color=auto'
alias fgrep='fgrep --color=auto'
alias egrep='egrep --color=auto'
alias ll='ls -alF'
alias la='ls -A'
alias l='ls -CF'
cd ~
`

func shellArgs(sh, dataDir string) []string {
	if filepath.Base(sh) != "bash" {
		return []string{"-l"}
	}
	rc := filepath.Join(dataDir, "terminal-bashrc")
	if cur, err := os.ReadFile(rc); err != nil || string(cur) != bashRC {
		if os.WriteFile(rc, []byte(bashRC), 0o644) != nil {
			return []string{"-l"}
		}
	}
	return []string{"--rcfile", rc, "-i"}
}

type lastLogin struct {
	At   time.Time `json:"at"`
	From string    `json:"from"`
}

func swapLastLogin(dataDir, from string) *lastLogin {
	file := filepath.Join(dataDir, "terminal-last.json")
	var prev *lastLogin
	if b, err := os.ReadFile(file); err == nil {
		var l lastLogin
		if json.Unmarshal(b, &l) == nil && !l.At.IsZero() {
			prev = &l
		}
	}
	if b, err := json.Marshal(lastLogin{At: time.Now(), From: from}); err == nil {
		os.WriteFile(file, b, 0o600)
	}
	return prev
}

func terminalWelcome(version string, list []servers.View, last *lastLogin) string {
	var u syscall.Utsname
	kernel, machine := "", ""
	if syscall.Uname(&u) == nil {
		kernel, machine = utsString(u.Release[:]), utsString(u.Machine[:])
	}
	ifName, ip := primaryIPv4()
	var b strings.Builder
	line := func(s string) { b.WriteString(s + "\r\n") }
	head := "Welcome to BlockHost OS " + version
	if kernel != "" {
		head += " (GNU/Linux " + kernel + " " + machine + ")"
	}
	line(head)
	line("")
	if ip != "" {
		line(" * Web panel:     https://" + ip)
	}
	line(" * Help:          https://github.com/innovateprogram/blockhost")
	line("")
	line(" System information as of " + time.Now().Format("Mon Jan 2 03:04:05 PM MST 2006"))
	line("")
	left := [][2]string{
		{"System load:", loadAvg()},
		{"Usage of /:", diskUsage("/")},
		{"Memory usage:", memUsage("MemTotal", "MemAvailable")},
		{"Swap usage:", memUsage("SwapTotal", "SwapFree")},
	}
	right := [][2]string{{"Processes:", strconv.Itoa(processCount())}}
	if ip != "" {
		right = append(right, [2]string{"IPv4 address for " + ifName + ":", ip})
	}
	width := 0
	for _, r := range right {
		width = max(width, len(r[0]))
	}
	for i, l := range left {
		s := fmt.Sprintf("  %-13s %-18s", l[0], l[1])
		if i < len(right) {
			s += fmt.Sprintf(" %-*s %s", width, right[i][0], right[i][1])
		}
		line(strings.TrimRight(s, " "))
	}
	running, stopped := 0, 0
	for _, v := range list {
		if v.State == servers.StateRunning || v.State == servers.StateStarting {
			running++
		} else {
			stopped++
		}
	}
	line("")
	if len(list) == 0 {
		line("  Minecraft servers: none yet")
	} else {
		line(fmt.Sprintf("  Minecraft servers: %d running, %d stopped", running, stopped))
	}
	line("")
	if last != nil {
		s := "Last login: " + last.At.Format("Mon Jan 2 15:04:05 2006")
		if last.From != "" {
			s += " from " + last.From
		}
		line(s)
	}
	return b.String()
}

func utsString(f []int8) string {
	var sb strings.Builder
	for _, c := range f {
		if c == 0 {
			break
		}
		sb.WriteByte(byte(c))
	}
	return sb.String()
}

func loadAvg() string {
	b, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "?"
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return "?"
	}
	return f[0]
}

func diskUsage(path string) string {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil || st.Blocks == 0 {
		return "?"
	}
	total := float64(st.Blocks) * float64(st.Bsize)
	free := float64(st.Bavail) * float64(st.Bsize)
	used := total - float64(st.Bfree)*float64(st.Bsize)
	pct := used / (used + free) * 100
	return fmt.Sprintf("%.1f%% of %.2fGB", pct, total/1e9)
}

func memUsage(totalKey, freeKey string) string {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return "?"
	}
	defer f.Close()
	vals := map[string]float64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		n, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 64)
		vals[k] = n
	}
	total := vals[totalKey]
	if total == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.0f%%", (total-vals[freeKey])/total*100)
}

func processCount() int {
	ents, _ := os.ReadDir("/proc")
	n := 0
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err == nil && e.IsDir() {
			n++
		}
	}
	return n
}

func primaryIPv4() (string, string) {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return "", ""
	}
	defer c.Close()
	local := c.LocalAddr().(*net.UDPAddr).IP
	ifcs, _ := net.Interfaces()
	for _, ifc := range ifcs {
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.Equal(local) {
				return ifc.Name, local.String()
			}
		}
	}
	return "", local.String()
}
