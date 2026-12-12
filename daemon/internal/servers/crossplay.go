package servers

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/runtimes"
)

const BedrockBasePort = 19132

var GeyserAPI = "https://download.geysermc.org/v2/projects"

type CrossplayStatus struct {
	Available    bool   `json:"available"`
	Enabled      bool   `json:"enabled"`
	Installed    bool   `json:"installed"`
	Port         int    `json:"port"`
	Reason       string `json:"reason,omitempty"`
	NeedsRestart bool   `json:"needsRestart"`
}

func crossplayPlatform(typ string) string {
	switch typ {
	case "paper":
		return "spigot"
	case "fabric":
		return "fabric"
	}
	return ""
}

func crossplayDir(dir, typ string) string {
	if typ == "fabric" {
		return filepath.Join(dir, "mods")
	}
	return filepath.Join(dir, "plugins")
}

func geyserConfig(dir, typ string) string {
	if typ == "fabric" {
		return filepath.Join(dir, "config", "Geyser-Fabric", "config.yml")
	}
	return filepath.Join(dir, "plugins", "Geyser-Spigot", "config.yml")
}

func crossplayJars(dir, typ string) []string {
	var out []string
	for _, pat := range []string{"Geyser*.jar", "geyser*.jar", "floodgate*.jar", "Floodgate*.jar"} {
		m, _ := filepath.Glob(filepath.Join(crossplayDir(dir, typ), pat))
		out = append(out, m...)
	}
	return out
}

func crossplayInstalled(dir, typ string) bool {
	hasG, hasF := false, false
	for _, p := range crossplayJars(dir, typ) {
		b := strings.ToLower(filepath.Base(p))
		hasG = hasG || strings.HasPrefix(b, "geyser")
		hasF = hasF || strings.HasPrefix(b, "floodgate")
	}
	return hasG && hasF
}

func (m *Manager) Crossplay(id string) (CrossplayStatus, error) {
	in, err := m.get(id)
	if err != nil {
		return CrossplayStatus{}, err
	}
	cfg := in.Config()
	st := CrossplayStatus{Enabled: cfg.Crossplay, Port: cfg.BedrockPort, Installed: crossplayInstalled(in.dir, cfg.Type)}
	if crossplayPlatform(cfg.Type) == "" {
		st.Reason = "Bedrock crossplay needs a Paper or Fabric server. Vanilla servers cannot load Geyser."
		return st, nil
	}
	st.Available = true
	in.mu.Lock()
	st.NeedsRestart = in.crossplayPending && in.state == StateRunning
	in.mu.Unlock()
	return st, nil
}

func (m *Manager) bedrockPort(self string) int {
	used := map[int]bool{}
	for _, in := range m.all() {
		c := in.Config()
		if c.ID != self && c.BedrockPort > 0 {
			used[c.BedrockPort] = true
		}
	}
	for p := BedrockBasePort; p < BedrockBasePort+200; p++ {
		if used[p] {
			continue
		}
		if l, err := net.ListenPacket("udp", ":"+strconv.Itoa(p)); err == nil {
			l.Close()
			return p
		}
	}
	return 0
}

func (m *Manager) StartCrossplay(id string, on bool) (*jobs.Job, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	cfg := in.Config()
	if crossplayPlatform(cfg.Type) == "" {
		return nil, badRequest("Bedrock crossplay needs a Paper or Fabric server")
	}
	if !cfg.Installed {
		return nil, conflict("server is not installed")
	}
	if err := in.beginTask("crossplay setup"); err != nil {
		return nil, err
	}
	title := "Turn on Bedrock crossplay"
	if !on {
		title = "Turn off Bedrock crossplay"
	}
	return m.jobs.Start("crossplay", id, title, func(j *jobs.Job) error {
		defer in.endTask()
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
		defer cancel()
		if on {
			return m.enableCrossplay(ctx, in, j.Log)
		}
		return m.disableCrossplay(in, j.Log)
	}), nil
}

func (m *Manager) saveCrossplay(in *Instance, on bool, port int) error {
	in.mu.Lock()
	in.cfg.Crossplay = on
	if port > 0 {
		in.cfg.BedrockPort = port
	}
	in.crossplayPending = in.state == StateRunning || in.state == StateStarting
	cfg := in.cfg
	in.mu.Unlock()
	if err := m.store.SaveServer(cfg); err != nil {
		return err
	}
	if cfg.Public {
		m.requestPublicSync()
	}
	return nil
}

func (m *Manager) enableCrossplay(ctx context.Context, in *Instance, log func(string)) error {
	cfg := in.Config()
	platform := crossplayPlatform(cfg.Type)
	port := cfg.BedrockPort
	if port == 0 {
		port = m.bedrockPort(cfg.ID)
		if port == 0 {
			return fmt.Errorf("no free UDP port found from %d", BedrockBasePort)
		}
	}
	dir := crossplayDir(in.dir, cfg.Type)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, old := range crossplayJars(in.dir, cfg.Type) {
		os.Remove(old)
	}
	err := func() error {
		if cfg.Type == "fabric" {
			for _, p := range []struct{ project, name, file string }{{"geyser", "Geyser", "Geyser-Fabric.jar"}, {"floodgate", "Floodgate", "Floodgate-Fabric.jar"}} {
				if err := downloadModrinth(ctx, p.project, p.name, "fabric", cfg.Version, filepath.Join(dir, p.file), log); err != nil {
					return err
				}
			}
			return ensureFabricAPI(ctx, in.dir, cfg.Version, log)
		}
		for _, p := range []struct{ project, file string }{{"geyser", "Geyser-" + platform + ".jar"}, {"floodgate", "floodgate-" + platform + ".jar"}} {
			if err := downloadGeyserMC(ctx, p.project, platform, filepath.Join(dir, p.file), log); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		for _, j := range crossplayJars(in.dir, cfg.Type) {
			os.Remove(j)
		}
		return err
	}
	if err := writeGeyserConfig(in.dir, cfg.Type, port); err != nil {
		return err
	}
	if err := m.saveCrossplay(in, true, port); err != nil {
		return err
	}
	log(fmt.Sprintf("Bedrock players connect to this server's address on port %d (UDP).", port))
	if in.View().State == StateRunning {
		log("Restart the server to turn crossplay on.")
	}
	return nil
}

func (m *Manager) disableCrossplay(in *Instance, log func(string)) error {
	cfg := in.Config()
	for _, p := range crossplayJars(in.dir, cfg.Type) {
		if err := os.Remove(p); err != nil {
			return err
		}
		log("Removed " + filepath.Base(p))
	}
	if err := m.saveCrossplay(in, false, 0); err != nil {
		return err
	}
	if in.View().State == StateRunning {
		log("Restart the server to finish turning crossplay off.")
	}
	return nil
}

type geyserBuild struct {
	Version   string `json:"version"`
	Build     int    `json:"build"`
	Downloads map[string]struct {
		Name   string `json:"name"`
		SHA256 string `json:"sha256"`
	} `json:"downloads"`
}

func downloadGeyserMC(ctx context.Context, project, platform, dest string, log func(string)) error {
	base := GeyserAPI + "/" + project + "/versions/latest/builds/latest"
	var b geyserBuild
	if err := runtimes.GetJSON(ctx, base, &b); err != nil {
		return fmt.Errorf("could not reach GeyserMC: %w", err)
	}
	d, ok := b.Downloads[platform]
	if !ok {
		return fmt.Errorf("GeyserMC has no %s build of %s", platform, project)
	}
	log(fmt.Sprintf("Downloading %s %s (build %d)...", project, b.Version, b.Build))
	return runtimes.Download(ctx, base+"/downloads/"+platform, dest, &runtimes.Artifact{SHA256: d.SHA256}, nil)
}

func ensureFabricAPI(ctx context.Context, dir, mcVersion string, log func(string)) error {
	m, _ := filepath.Glob(filepath.Join(dir, "mods", "fabric-api*.jar"))
	if len(m) > 0 {
		return nil
	}
	return downloadModrinth(ctx, "fabric-api", "Fabric API", "fabric", mcVersion, filepath.Join(dir, "mods", "fabric-api.jar"), log)
}

func downloadModrinth(ctx context.Context, project, name, loader, mcVersion, dest string, log func(string)) error {
	q := ModrinthAPI + "/project/" + project + "/version?loaders=" + url.QueryEscape(`["`+loader+`"]`) + "&game_versions=" + url.QueryEscape(`["`+mcVersion+`"]`)
	var versions []modrinthVersion
	if err := runtimes.GetJSON(ctx, q, &versions); err != nil {
		return fmt.Errorf("could not reach Modrinth to download %s: %w", name, err)
	}
	if len(versions) == 0 || len(versions[0].Files) == 0 {
		return fmt.Errorf("%s does not have a %s build for Minecraft %s yet. It usually catches up within a few days of a new Minecraft release, or you can change the server to a version it supports.", name, strings.ToUpper(loader[:1])+loader[1:], mcVersion)
	}
	v := versions[0]
	f := v.Files[0]
	for _, c := range v.Files {
		if c.Primary {
			f = c
		}
	}
	log("Downloading " + name + " " + v.VersionNumber + "...")
	return runtimes.Download(ctx, f.URL, dest, &runtimes.Artifact{SHA1: f.Hashes.SHA1}, nil)
}

func writeGeyserConfig(dir, typ string, port int) error {
	p := geyserConfig(dir, typ)
	if _, err := os.Stat(p); err == nil {
		return setGeyserPort(p, port)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf("bedrock:\n  port: %d\nremote:\n  auth-type: floodgate\n", port)
	return os.WriteFile(p, []byte(body), 0o644)
}

var portLine = regexp.MustCompile(`^(\s+port:\s*)(\d+)(.*)$`)

func setGeyserPort(path string, port int) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := strings.Split(string(b), "\n")
	inBedrock := false
	changed := false
	for i, l := range lines {
		if len(l) > 0 && l[0] != ' ' && l[0] != '#' {
			inBedrock = strings.HasPrefix(l, "bedrock:")
			continue
		}
		if inBedrock {
			if mm := portLine.FindStringSubmatch(l); mm != nil {
				want := mm[1] + strconv.Itoa(port) + mm[3]
				if l != want {
					lines[i] = want
					changed = true
				}
				break
			}
		}
	}
	if !changed {
		return nil
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
}

func (m *Manager) prepareCrossplay(in *Instance) {
	cfg := in.cfg
	in.crossplayPending = false
	if !cfg.Crossplay || cfg.BedrockPort == 0 {
		return
	}
	if err := setGeyserPort(geyserConfig(in.dir, cfg.Type), cfg.BedrockPort); err != nil && !os.IsNotExist(err) {
		in.logf("Could not set the Bedrock port: %s", err)
	}
}
