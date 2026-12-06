package system

import (
	"context"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type NetInterface struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Up        bool     `json:"up"`
	Carrier   bool     `json:"carrier"`
	Addresses []string `json:"addresses"`
}

type NetworkStatus struct {
	Online     bool           `json:"online"`
	Wifi       bool           `json:"wifi"`
	Interfaces []NetInterface `json:"interfaces"`
}

func ifaceKind(name string) string {
	base := filepath.Join("/sys/class/net", name)
	if _, err := os.Stat(filepath.Join(base, "wireless")); err == nil {
		return "wifi"
	}
	if _, err := os.Stat(filepath.Join(base, "phy80211")); err == nil {
		return "wifi"
	}
	if _, err := os.Stat(filepath.Join(base, "device")); err == nil {
		return "ethernet"
	}
	return ""
}

func readSys(name, file string) string {
	b, _ := os.ReadFile(filepath.Join("/sys/class/net", name, file))
	return strings.TrimSpace(string(b))
}

func globalAddrs(ifc net.Interface) []string {
	var out []string
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || !ipn.IP.IsGlobalUnicast() {
			continue
		}
		out = append(out, ipn.IP.String())
	}
	return out
}

func Network() NetworkStatus {
	st := NetworkStatus{Interfaces: []NetInterface{}}
	ifcs, _ := net.Interfaces()
	for _, ifc := range ifcs {
		if ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		kind := ifaceKind(ifc.Name)
		addrs := globalAddrs(ifc)
		if kind == "" && len(addrs) == 0 {
			continue
		}
		if kind == "" {
			kind = "other"
		}
		ni := NetInterface{
			Name:      ifc.Name,
			Kind:      kind,
			Up:        ifc.Flags&net.FlagUp != 0,
			Carrier:   readSys(ifc.Name, "carrier") == "1",
			Addresses: addrs,
		}
		if ni.Addresses == nil {
			ni.Addresses = []string{}
		}
		if len(addrs) > 0 && ni.Up {
			st.Online = true
		}
		if kind == "wifi" {
			st.Wifi = true
		}
		st.Interfaces = append(st.Interfaces, ni)
	}
	return st
}

func Online() bool {
	return Network().Online
}

func WifiInterface() string {
	entries, _ := os.ReadDir("/sys/class/net")
	var names []string
	for _, e := range entries {
		if ifaceKind(e.Name()) == "wifi" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

type WifiNetwork struct {
	SSID      string `json:"ssid"`
	Signal    int    `json:"signal"`
	Security  string `json:"security"`
	Saved     bool   `json:"saved"`
	Connected bool   `json:"connected"`
}

type WifiStatus struct {
	Available bool     `json:"available"`
	Interface string   `json:"interface"`
	State     string   `json:"state"`
	SSID      string   `json:"ssid"`
	Signal    int      `json:"signal"`
	Addresses []string `json:"addresses"`
	Saved     []string `json:"saved"`
}

const wpaDir = "/run/wpa_supplicant"

var wifiMu sync.Mutex

func wpaCLI(ctx context.Context, iface string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	full := append([]string{"-p", wpaDir, "-i", iface}, args...)
	out, err := exec.CommandContext(ctx, "wpa_cli", full...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil {
		if s == "" {
			s = err.Error()
		}
		return "", &Error{Msg: "wpa_cli: " + s}
	}
	if s == "FAIL" || strings.HasPrefix(s, "FAIL-") {
		return s, &Error{Msg: fmt.Sprintf("wpa_cli %s: %s", args[0], s)}
	}
	return s, nil
}

func unblockWifi() {
	entries, _ := filepath.Glob("/sys/class/rfkill/rfkill*")
	for _, e := range entries {
		if readFile(filepath.Join(e, "type")) == "wlan" && readFile(filepath.Join(e, "soft")) == "1" {
			os.WriteFile(filepath.Join(e, "soft"), []byte("0"), 0o644)
		}
	}
}

func readFile(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

func ensureWpa(ctx context.Context, iface string) error {
	if err := needRoot(); err != nil {
		return err
	}
	if _, err := exec.LookPath("wpa_cli"); err != nil {
		return &Error{Msg: "wpa_supplicant is not installed"}
	}
	conf := fmt.Sprintf("/etc/wpa_supplicant/wpa_supplicant-%s.conf", iface)
	if _, err := os.Stat(conf); err != nil {
		if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(conf, []byte("ctrl_interface="+wpaDir+"\nupdate_config=1\n"), 0o600); err != nil {
			return err
		}
	}
	unblockWifi()
	sock := filepath.Join(wpaDir, iface)
	if _, err := os.Stat(sock); err == nil {
		return nil
	}
	if _, err := run(ctx, "systemctl", "enable", "--now", "wpa_supplicant@"+iface+".service"); err != nil {
		return err
	}
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &Error{Msg: "wpa_supplicant did not start for " + iface}
}

func decodeSSID(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		switch s[i+1] {
		case 'x':
			if i+3 < len(s) {
				if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
					b.WriteByte(byte(v))
					i += 3
					continue
				}
			}
			b.WriteByte(c)
		case 'n':
			b.WriteByte('\n')
			i++
		case 'r':
			b.WriteByte('\r')
			i++
		case 't':
			b.WriteByte('\t')
			i++
		case 'e':
			b.WriteByte(27)
			i++
		default:
			b.WriteByte(s[i+1])
			i++
		}
	}
	return b.String()
}

func signalPercent(dbm int) int {
	p := 2 * (dbm + 100)
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

func security(flags string) string {
	switch {
	case strings.Contains(flags, "EAP"):
		return "enterprise"
	case strings.Contains(flags, "PSK"):
		return "wpa"
	case strings.Contains(flags, "SAE"):
		return "sae"
	case strings.Contains(flags, "WEP"):
		return "wep"
	}
	return "open"
}

type savedNet struct {
	id      string
	ssid    string
	current bool
}

func savedNetworks(ctx context.Context, iface string) []savedNet {
	out, err := wpaCLI(ctx, iface, "list_networks")
	if err != nil {
		return nil
	}
	var res []savedNet
	for _, line := range strings.Split(out, "\n")[1:] {
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			continue
		}
		res = append(res, savedNet{id: f[0], ssid: decodeSSID(f[1]), current: len(f) > 3 && strings.Contains(f[3], "CURRENT")})
	}
	return res
}

func statusMap(ctx context.Context, iface string) map[string]string {
	m := map[string]string{}
	out, err := wpaCLI(ctx, iface, "status")
	if err != nil {
		return m
	}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[k] = v
		}
	}
	return m
}

func ifaceAddrs(name string) []string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return []string{}
	}
	a := globalAddrs(*ifc)
	if a == nil {
		return []string{}
	}
	return a
}

func WifiState(ctx context.Context) WifiStatus {
	iface := WifiInterface()
	st := WifiStatus{Interface: iface, Available: iface != "", State: "off", Addresses: []string{}, Saved: []string{}}
	if iface == "" {
		return st
	}
	if _, err := os.Stat(filepath.Join(wpaDir, iface)); err != nil {
		return st
	}
	wifiMu.Lock()
	defer wifiMu.Unlock()
	m := statusMap(ctx, iface)
	st.State = "disconnected"
	if m["wpa_state"] == "COMPLETED" {
		st.State = "connected"
		st.SSID = decodeSSID(m["ssid"])
		st.Addresses = ifaceAddrs(iface)
		if out, err := wpaCLI(ctx, iface, "signal_poll"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if v, ok := strings.CutPrefix(line, "RSSI="); ok {
					if n, err := strconv.Atoi(v); err == nil {
						st.Signal = signalPercent(n)
					}
				}
			}
		}
	} else if s := m["wpa_state"]; s == "ASSOCIATING" || s == "ASSOCIATED" || s == "4WAY_HANDSHAKE" || s == "GROUP_HANDSHAKE" || s == "AUTHENTICATING" {
		st.State = "connecting"
	}
	seen := map[string]bool{}
	for _, n := range savedNetworks(ctx, iface) {
		if !seen[n.ssid] {
			st.Saved = append(st.Saved, n.ssid)
			seen[n.ssid] = true
		}
	}
	return st
}

func scanResults(ctx context.Context, iface string) []WifiNetwork {
	out, err := wpaCLI(ctx, iface, "scan_results")
	if err != nil {
		return nil
	}
	best := map[string]WifiNetwork{}
	for _, line := range strings.Split(out, "\n")[1:] {
		f := strings.Split(line, "\t")
		if len(f) < 5 {
			continue
		}
		ssid := decodeSSID(f[4])
		if ssid == "" || strings.Trim(ssid, "\x00") == "" {
			continue
		}
		dbm, _ := strconv.Atoi(f[2])
		n := WifiNetwork{SSID: ssid, Signal: signalPercent(dbm), Security: security(f[3])}
		if old, ok := best[ssid]; !ok || n.Signal > old.Signal {
			best[ssid] = n
		}
	}
	res := make([]WifiNetwork, 0, len(best))
	for _, n := range best {
		res = append(res, n)
	}
	return res
}

func WifiScan(ctx context.Context) ([]WifiNetwork, error) {
	iface := WifiInterface()
	if iface == "" {
		return nil, &Error{Msg: "no Wi-Fi adapter found"}
	}
	wifiMu.Lock()
	defer wifiMu.Unlock()
	if err := ensureWpa(ctx, iface); err != nil {
		return nil, err
	}
	wpaCLI(ctx, iface, "scan")
	var nets []WifiNetwork
	for i := 0; i < 8; i++ {
		time.Sleep(time.Second)
		nets = scanResults(ctx, iface)
		if i >= 3 && len(nets) > 0 {
			break
		}
	}
	m := statusMap(ctx, iface)
	cur := ""
	if m["wpa_state"] == "COMPLETED" {
		cur = decodeSSID(m["ssid"])
	}
	saved := map[string]bool{}
	for _, s := range savedNetworks(ctx, iface) {
		saved[s.ssid] = true
	}
	for i := range nets {
		nets[i].Saved = saved[nets[i].SSID]
		nets[i].Connected = nets[i].SSID == cur
	}
	sort.Slice(nets, func(i, j int) bool {
		if nets[i].Connected != nets[j].Connected {
			return nets[i].Connected
		}
		if nets[i].Signal != nets[j].Signal {
			return nets[i].Signal > nets[j].Signal
		}
		return strings.ToLower(nets[i].SSID) < strings.ToLower(nets[j].SSID)
	})
	return nets, nil
}

func validPassphrase(p string) bool {
	for _, r := range p {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

func WifiConnect(ctx context.Context, ssid, password string, hidden bool) (WifiStatus, error) {
	iface := WifiInterface()
	if iface == "" {
		return WifiStatus{}, &Error{Msg: "no Wi-Fi adapter found"}
	}
	if ssid == "" || len(ssid) > 32 {
		return WifiStatus{}, &Error{Msg: "the network name must be 1 to 32 bytes"}
	}
	if !validPassphrase(password) {
		return WifiStatus{}, &Error{Msg: "the password contains characters that are not allowed"}
	}
	wifiMu.Lock()
	err := connectLocked(ctx, iface, ssid, password, hidden)
	wifiMu.Unlock()
	if err != nil {
		return WifiStatus{}, err
	}
	for i := 0; i < 40 && len(ifaceAddrs(iface)) == 0; i++ {
		time.Sleep(500 * time.Millisecond)
	}
	return WifiState(ctx), nil
}

func connectLocked(ctx context.Context, iface, ssid, password string, hidden bool) error {
	if err := ensureWpa(ctx, iface); err != nil {
		return err
	}
	sec := ""
	if !hidden {
		for _, n := range scanResults(ctx, iface) {
			if n.SSID == ssid {
				sec = n.Security
			}
		}
		if sec == "" {
			return &Error{Msg: fmt.Sprintf("%s is out of range. Scan again or add it as a hidden network.", ssid)}
		}
	} else if password == "" {
		sec = "open"
	} else {
		sec = "wpa"
	}
	switch sec {
	case "enterprise":
		return &Error{Msg: "enterprise (802.1X) Wi-Fi is not supported"}
	case "wep":
		return &Error{Msg: "WEP Wi-Fi is not supported because it is insecure"}
	case "wpa", "sae":
		if len(password) < 8 || len(password) > 63 {
			if !(len(password) == 64 && isHex(password)) {
				return &Error{Msg: "Wi-Fi passwords are 8 to 63 characters long"}
			}
		}
	}
	for _, n := range savedNetworks(ctx, iface) {
		if n.ssid == ssid {
			wpaCLI(ctx, iface, "remove_network", n.id)
		}
	}
	id, err := wpaCLI(ctx, iface, "add_network")
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	set := func(k, v string) error {
		_, err := wpaCLI(ctx, iface, "set_network", id, k, v)
		return err
	}
	steps := [][2]string{{"ssid", hex.EncodeToString([]byte(ssid))}}
	switch sec {
	case "open":
		steps = append(steps, [2]string{"key_mgmt", "NONE"})
	case "sae":
		steps = append(steps, [2]string{"key_mgmt", "SAE"}, [2]string{"ieee80211w", "2"}, [2]string{"sae_password", `"` + password + `"`})
	default:
		psk := password
		if len(password) != 64 {
			key, err := pbkdf2.Key(sha1.New, password, []byte(ssid), 4096, 32)
			if err != nil {
				return err
			}
			psk = hex.EncodeToString(key)
		}
		steps = append(steps, [2]string{"key_mgmt", "WPA-PSK"}, [2]string{"psk", psk})
	}
	if hidden {
		steps = append(steps, [2]string{"scan_ssid", "1"})
	}
	for _, s := range steps {
		if err := set(s[0], s[1]); err != nil {
			wpaCLI(ctx, iface, "remove_network", id)
			return err
		}
	}
	if _, err := wpaCLI(ctx, iface, "select_network", id); err != nil {
		wpaCLI(ctx, iface, "remove_network", id)
		return err
	}
	ok := false
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		m := statusMap(ctx, iface)
		if m["wpa_state"] == "COMPLETED" && decodeSSID(m["ssid"]) == ssid {
			ok = true
			break
		}
	}
	if !ok {
		wpaCLI(ctx, iface, "remove_network", id)
	}
	wpaCLI(ctx, iface, "enable_network", "all")
	wpaCLI(ctx, iface, "save_config")
	if !ok {
		if sec == "open" {
			return &Error{Msg: fmt.Sprintf("Could not connect to %s.", ssid)}
		}
		return &Error{Msg: fmt.Sprintf("Could not connect to %s. Check the password and try again.", ssid)}
	}
	return nil
}

func isHex(s string) bool {
	_, err := hex.DecodeString(s)
	return err == nil
}

func WifiForget(ctx context.Context, ssid string) error {
	iface := WifiInterface()
	if iface == "" {
		return &Error{Msg: "no Wi-Fi adapter found"}
	}
	wifiMu.Lock()
	defer wifiMu.Unlock()
	if err := ensureWpa(ctx, iface); err != nil {
		return err
	}
	found := false
	for _, n := range savedNetworks(ctx, iface) {
		if n.ssid == ssid {
			wpaCLI(ctx, iface, "remove_network", n.id)
			found = true
		}
	}
	if !found {
		return &Error{Msg: ssid + " is not saved"}
	}
	_, err := wpaCLI(ctx, iface, "save_config")
	return err
}

const WifiSetupUnit = "blockhost-wifi-setup"

func WatchConsoleWifi(ctx context.Context) {
	if !IsRoot() || !HasSystemd() || !unitExists(WifiSetupUnit) {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
	}
	offered := false
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		online := Online()
		if online {
			offered = false
		} else if !offered && WifiInterface() != "" && !unitActive(ctx, UIUnit) {
			offered = true
			exec.CommandContext(ctx, "systemctl", "--no-block", "start", WifiSetupUnit+".service").Run()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func unitActive(ctx context.Context, unit string) bool {
	out, _ := exec.CommandContext(ctx, "systemctl", "is-active", unit).Output()
	return strings.TrimSpace(string(out)) == "active"
}
