package servers

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"blockhost/daemon/internal/runtimes"
)

func heapSizes(ramMB int) (initMB, maxMB int) {
	overhead := ramMB * 12 / 100
	if overhead < 384 {
		overhead = 384
	}
	if overhead > 1536 {
		overhead = 1536
	}
	maxMB = ramMB - overhead
	if maxMB < 512 {
		maxMB = 512
	}
	initMB = 1024
	if initMB > maxMB {
		initMB = maxMB
	}
	return initMB, maxMB
}

func jvmArgs(ramMB, javaMajor int) []string {
	initMB, maxMB := heapSizes(ramMB)
	args := []string{"-Xms" + strconv.Itoa(initMB) + "M", "-Xmx" + strconv.Itoa(maxMB) + "M"}
	args = append(args, aikarFlags(ramMB)...)
	if javaMajor >= 12 {
		args = append(args, "-XX:G1PeriodicGCInterval=300000")
	}
	return args
}

func aikarFlags(ramMB int) []string {
	newSize, maxNew, region, reserve, ihop := "30", "40", "8M", "20", "15"
	if ramMB >= 12*1024 {
		newSize, maxNew, region, reserve, ihop = "40", "50", "16M", "15", "20"
	}
	return []string{
		"-XX:+UseG1GC",
		"-XX:+ParallelRefProcEnabled",
		"-XX:MaxGCPauseMillis=200",
		"-XX:+UnlockExperimentalVMOptions",
		"-XX:+DisableExplicitGC",
		"-XX:G1NewSizePercent=" + newSize,
		"-XX:G1MaxNewSizePercent=" + maxNew,
		"-XX:G1HeapRegionSize=" + region,
		"-XX:G1ReservePercent=" + reserve,
		"-XX:G1HeapWastePercent=5",
		"-XX:G1MixedGCCountTarget=4",
		"-XX:InitiatingHeapOccupancyPercent=" + ihop,
		"-XX:G1MixedGCLiveThresholdPercent=90",
		"-XX:G1RSetUpdatingPauseTimePercent=5",
		"-XX:SurvivorRatio=32",
		"-XX:+PerfDisableSharedMem",
		"-XX:MaxTenuringThreshold=1",
		"-Dusing.aikars.flags=https://mcflags.emc.gs",
		"-Daikars.new.flags=true",
	}
}

var managedKeys = map[string]bool{
	"server-port":           true,
	"enable-rcon":           true,
	"rcon.port":             true,
	"rcon.password":         true,
	"broadcast-rcon-to-ops": true,
}

type Property struct {
	Key     string `json:"key"`
	Value   string `json:"value"`
	Managed bool   `json:"managed"`
}

func readProperties(path string) ([]Property, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return []Property{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := []Property{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		t := strings.TrimSpace(sc.Text())
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "!") {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		p := Property{Key: k, Value: unescapeProp(strings.TrimSpace(v)), Managed: managedKeys[k]}
		if k == "rcon.password" {
			p.Value = ""
		}
		out = append(out, p)
	}
	return out, sc.Err()
}

func unescapeProp(v string) string {
	if !strings.Contains(v, `\`) {
		return v
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			switch v[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'u':
				if i+4 < len(v) {
					if r, err := strconv.ParseUint(v[i+1:i+5], 16, 32); err == nil {
						b.WriteRune(rune(r))
						i += 4
						continue
					}
				}
				b.WriteByte('u')
			default:
				b.WriteByte(v[i])
			}
			continue
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

func escapeProp(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
		case r == ':' || r == '=':
			b.WriteRune('\\')
			b.WriteRune(r)
		case r > 0x7e:
			b.WriteString(fmt.Sprintf(`\u%04x`, r))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (in *Instance) propertiesPath() string {
	return filepath.Join(in.dir, "server.properties")
}

func (in *Instance) property(key, def string) string {
	props, err := readProperties(in.propertiesPath())
	if err != nil {
		return def
	}
	for _, p := range props {
		if p.Key == key && p.Value != "" {
			return p.Value
		}
	}
	return def
}

func (m *Manager) Properties(id string) ([]Property, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	return readProperties(in.propertiesPath())
}

var propKeyRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func (m *Manager) SetProperties(id string, values map[string]string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	set := map[string]string{}
	for k, v := range values {
		if managedKeys[k] {
			continue
		}
		if !propKeyRe.MatchString(k) {
			return badRequest("invalid property name %q", k)
		}
		if strings.ContainsAny(v, "\x00") || len(v) > 4096 {
			return badRequest("invalid value for %s", k)
		}
		set[k] = escapeProp(v)
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	return updateProperties(in.propertiesPath(), set, nil)
}

type UpdateRequest struct {
	Name  *string `json:"name"`
	RAMMB *int    `json:"ramMB"`
	Port  *int    `json:"port"`
}

func (m *Manager) Update(id string, req UpdateRequest) (View, error) {
	in, err := m.get(id)
	if err != nil {
		return View{}, err
	}
	cfg := in.Config()
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" || len(n) > 48 {
			return View{}, badRequest("name must be 1 to 48 characters")
		}
		cfg.Name = n
	}
	if req.RAMMB != nil {
		maxRAM := int(m.totalMem / (1 << 20))
		if *req.RAMMB < 512 || (maxRAM > 0 && *req.RAMMB > maxRAM) {
			return View{}, badRequest("RAM must be between 512 MB and %d MB", maxRAM)
		}
		cfg.RAMMB = *req.RAMMB
	}
	if req.Port != nil && *req.Port != cfg.Port {
		p := *req.Port
		if p < 1024 || p > 65535 {
			return View{}, badRequest("port must be between 1024 and 65535")
		}
		for _, other := range m.all() {
			oc := other.Config()
			if oc.ID != id && (oc.Port == p || oc.RconPort == p) {
				return View{}, conflict("port %d is already used by another server", p)
			}
		}
		if p == cfg.RconPort {
			return View{}, conflict("port %d is used for RCON", p)
		}
		in.mu.Lock()
		state := in.state
		in.mu.Unlock()
		if state != StateStopped && state != StateCrashed && state != StateInstallFailed {
			return View{}, conflict("stop the server before changing its port")
		}
		if !portFree(p) {
			return View{}, conflict("port %d is in use by another program", p)
		}
		cfg.Port = p
	}
	in.mu.Lock()
	in.cfg = cfg
	in.mu.Unlock()
	if err := m.store.SaveServer(cfg); err != nil {
		return View{}, err
	}
	if req.Port != nil && cfg.Public {
		m.requestPublicSync()
	}
	if cfg.Installed {
		in.mu.Lock()
		err := writeProperties(in.dir, cfg)
		in.mu.Unlock()
		if err != nil {
			return View{}, err
		}
	}
	return in.View(), nil
}

type Player struct {
	UUID   string `json:"uuid"`
	Bypass bool   `json:"bypassesPlayerLimit,omitempty"`
	Name   string `json:"name"`
	Level  int    `json:"level,omitempty"`
}

var listFiles = map[string]string{"whitelist": "whitelist.json", "ops": "ops.json"}

var playerNameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,16}$`)

func (in *Instance) readList(list string) ([]Player, error) {
	b, err := os.ReadFile(filepath.Join(in.dir, listFiles[list]))
	if os.IsNotExist(err) {
		return []Player{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Player
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Player{}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

func (m *Manager) PlayerList(id, list string) ([]Player, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	if _, ok := listFiles[list]; !ok {
		return nil, ErrNotFound
	}
	return in.readList(list)
}

func offlineUUID(name string) string {
	h := md5.Sum([]byte("OfflinePlayer:" + name))
	h[6] = h[6]&0x0f | 0x30
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func lookupUUID(ctx context.Context, name string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.mojang.com/users/profiles/minecraft/"+name, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", runtimes.UserAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNoContent {
		return "", "", badRequest("no Minecraft account is named %q", name)
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("Mojang lookup failed: %s", resp.Status)
	}
	var p struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&p); err != nil {
		return "", "", err
	}
	if len(p.ID) != 32 {
		return "", "", errors.New("unexpected Mojang response")
	}
	id := p.ID[0:8] + "-" + p.ID[8:12] + "-" + p.ID[12:16] + "-" + p.ID[16:20] + "-" + p.ID[20:32]
	return id, p.Name, nil
}

func (in *Instance) onlineMode() bool {
	return !strings.EqualFold(strings.TrimSpace(in.property("online-mode", "true")), "false")
}

func (in *Instance) writeList(list string, players []Player) error {
	raw := make([]map[string]any, 0, len(players))
	for _, p := range players {
		e := map[string]any{"uuid": p.UUID, "name": p.Name}
		if list == "ops" {
			lvl := p.Level
			if lvl == 0 {
				lvl = 4
			}
			e["level"] = lvl
			e["bypassesPlayerLimit"] = p.Bypass
		}
		raw = append(raw, e)
	}
	b, _ := json.MarshalIndent(raw, "", "  ")
	path := filepath.Join(in.dir, listFiles[list])
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (m *Manager) PlayerListChange(ctx context.Context, id, list, name string, add bool) ([]Player, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	if _, ok := listFiles[list]; !ok {
		return nil, ErrNotFound
	}
	if !playerNameRe.MatchString(name) {
		return nil, badRequest("invalid player name")
	}
	in.mu.Lock()
	live := in.live()
	in.mu.Unlock()
	online := in.onlineMode()
	if live && online {
		var cmd string
		switch {
		case list == "whitelist" && add:
			cmd = "whitelist add " + name
		case list == "whitelist":
			cmd = "whitelist remove " + name
		case add:
			cmd = "op " + name
		default:
			cmd = "deop " + name
		}
		if err := in.command(cmd); err != nil {
			return nil, err
		}
		time.Sleep(1500 * time.Millisecond)
		return in.readList(list)
	}
	players, err := in.readList(list)
	if err != nil {
		return nil, err
	}
	idx := -1
	for i, p := range players {
		if strings.EqualFold(p.Name, name) {
			idx = i
		}
	}
	if add {
		if idx >= 0 && (online || players[idx].UUID == offlineUUID(players[idx].Name)) {
			return players, nil
		}
		var uuid, real string
		if online {
			uuid, real, err = lookupUUID(ctx, name)
			if err != nil {
				return nil, err
			}
		} else {
			uuid, real = offlineUUID(name), name
		}
		p := Player{UUID: uuid, Name: real}
		if list == "ops" {
			p.Level = 4
		}
		if idx >= 0 {
			p.Level, p.Bypass = players[idx].Level, players[idx].Bypass
			players[idx] = p
		} else {
			players = append(players, p)
		}
	} else {
		if idx < 0 {
			return players, nil
		}
		players = append(players[:idx], players[idx+1:]...)
	}
	if err := in.writeList(list, players); err != nil {
		return nil, err
	}
	if live {
		if list == "whitelist" {
			in.command("whitelist reload")
		} else {
			in.logf("Operator list changed. On an offline-mode server this applies after a restart.")
		}
	}
	return in.readList(list)
}

func (in *Instance) fixPlayerUUIDs(ctx context.Context) {
	online := in.onlineMode()
	for list := range listFiles {
		players, err := in.readList(list)
		if err != nil || len(players) == 0 {
			continue
		}
		changed := 0
		for i, p := range players {
			if !playerNameRe.MatchString(p.Name) {
				continue
			}
			off := offlineUUID(p.Name)
			if !online && !strings.EqualFold(p.UUID, off) {
				players[i].UUID = off
				changed++
			} else if online && strings.EqualFold(p.UUID, off) {
				lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
				id, real, err := lookupUUID(lctx, p.Name)
				cancel()
				if err == nil {
					players[i].UUID, players[i].Name = id, real
					changed++
				}
			}
		}
		if changed == 0 {
			continue
		}
		if err := in.writeList(list, players); err != nil {
			in.logf("Could not update %s: %s", listFiles[list], err)
			continue
		}
		mode := "offline"
		if online {
			mode = "online"
		}
		in.logf("Changed %d %s entries to %s-mode player IDs.", changed, list, mode)
	}
}

var errWorld = errors.New("World folder is missing or not a folder")

func (in *Instance) worldPath() string {
	return filepath.Join(in.dir, filepath.Clean("/" + in.property("level-name", "world"))[1:])
}

func (in *Instance) worldIsDir() bool {
	fi, err := os.Stat(in.worldPath())
	return err == nil && fi.IsDir()
}

func (in *Instance) checkWorld() error {
	base := in.worldPath()
	for _, p := range []string{base, base + "_nether", base + "_the_end"} {
		fi, err := os.Stat(p)
		if err == nil && !fi.IsDir() {
			return errWorld
		}
		if err != nil && !os.IsNotExist(err) {
			return errWorld
		}
	}
	return nil
}

func (m *Manager) ramWarning(ramMB int) string {
	total := int(m.totalMem / (1 << 20))
	if total == 0 || ramMB <= total-2048 {
		return ""
	}
	return fmt.Sprintf("%d MB is more than total RAM minus 2 GB (%d MB). The system may run out of memory.", ramMB, max(total-2048, 0))
}
