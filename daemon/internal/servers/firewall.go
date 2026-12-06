package servers

import (
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

func firewallScript(ports []int) string {
	sort.Ints(ports)
	var b strings.Builder
	b.WriteString("table inet blockhost\ndelete table inet blockhost\ntable inet blockhost {\n")
	b.WriteString("\tset rcon {\n\t\ttype inet_service\n")
	if len(ports) > 0 {
		s := make([]string, len(ports))
		for i, p := range ports {
			s[i] = strconv.Itoa(p)
		}
		b.WriteString("\t\telements = { " + strings.Join(s, ", ") + " }\n")
	}
	b.WriteString("\t}\n")
	b.WriteString("\tchain input {\n\t\ttype filter hook input priority filter; policy accept;\n")
	b.WriteString("\t\tiifname != \"lo\" tcp dport @rcon drop\n\t}\n}\n")
	return b.String()
}

func (m *Manager) syncFirewall() error {
	if m.launcher.mode() != "systemd" {
		return nil
	}
	m.fwMu.Lock()
	defer m.fwMu.Unlock()
	var ports []int
	for _, in := range m.all() {
		if p := in.Config().RconPort; p > 0 {
			ports = append(ports, p)
		}
	}
	nft, err := exec.LookPath("nft")
	if err != nil {
		return fmt.Errorf("nft is not installed, so RCON cannot be limited to this machine")
	}
	cmd := exec.Command(nft, "-f", "-")
	cmd.Stdin = strings.NewReader(firewallScript(ports))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("could not apply the RCON firewall: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
