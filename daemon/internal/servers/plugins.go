package servers

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/runtimes"
)

var ModrinthAPI = "https://api.modrinth.com/v2"

var modrinthClient = &http.Client{Timeout: 20 * time.Second}

type PluginKind struct {
	Available bool     `json:"available"`
	Kind      string   `json:"kind"`
	Dir       string   `json:"dir"`
	Reason    string   `json:"reason,omitempty"`
	Loaders   []string `json:"-"`
	Type      string   `json:"-"`
}

type Plugin struct {
	File      string `json:"file"`
	Size      int64  `json:"size"`
	Enabled   bool   `json:"enabled"`
	ProjectID string `json:"projectId,omitempty"`
	Slug      string `json:"slug,omitempty"`
	Title     string `json:"title,omitempty"`
	Icon      string `json:"icon,omitempty"`
	Version   string `json:"version,omitempty"`
	Latest    string `json:"latest,omitempty"`
	Managed   bool   `json:"managed,omitempty"`
}

type PluginList struct {
	PluginKind
	Items        []Plugin `json:"items"`
	LookupError  string   `json:"lookupError,omitempty"`
	MinecraftVer string   `json:"minecraft"`
}

type PluginHit struct {
	ProjectID   string `json:"project_id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Icon        string `json:"icon_url"`
	Downloads   int64  `json:"downloads"`
	Installed   bool   `json:"installed"`
}

type PluginSearch struct {
	Hits  []PluginHit `json:"hits"`
	Total int         `json:"total_hits"`
}

type mrFile struct {
	URL      string `json:"url"`
	Filename string `json:"filename"`
	Primary  bool   `json:"primary"`
	Hashes   struct {
		SHA1 string `json:"sha1"`
	} `json:"hashes"`
}

type mrVersion struct {
	ID            string   `json:"id"`
	ProjectID     string   `json:"project_id"`
	VersionNumber string   `json:"version_number"`
	GameVersions  []string `json:"game_versions"`
	Files         []mrFile `json:"files"`
	Dependencies  []struct {
		ProjectID string `json:"project_id"`
		VersionID string `json:"version_id"`
		Type      string `json:"dependency_type"`
	} `json:"dependencies"`
}

type mrProject struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Icon  string `json:"icon_url"`
}

func pluginKind(typ string) PluginKind {
	switch typ {
	case "paper":
		return PluginKind{Available: true, Kind: "plugin", Dir: "plugins", Loaders: []string{"paper", "spigot", "bukkit"}, Type: "plugin"}
	case "fabric":
		return PluginKind{Available: true, Kind: "mod", Dir: "mods", Loaders: []string{"fabric"}, Type: "mod"}
	}
	return PluginKind{Kind: "plugin", Reason: "Vanilla servers cannot load plugins or mods. Create a Paper server for plugins or a Fabric server for mods."}
}

func mrDo(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, ModrinthAPI+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", runtimes.UserAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := modrinthClient.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach Modrinth: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return badRequest("not found on Modrinth")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Modrinth answered %s", resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func quoteList(xs []string) string {
	b, _ := json.Marshal(xs)
	return string(b)
}

func fileSHA1(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validJarName(name string) bool {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return false
	}
	return strings.HasSuffix(name, ".jar") || strings.HasSuffix(name, ".jar.disabled")
}

func (m *Manager) pluginTarget(id string) (*Instance, PluginKind, string, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, PluginKind{}, "", err
	}
	cfg := in.Config()
	k := pluginKind(cfg.Type)
	return in, k, cfg.Version, nil
}

func scanJars(dir string) []Plugin {
	entries, _ := os.ReadDir(dir)
	var out []Plugin
	for _, e := range entries {
		if e.IsDir() || !validJarName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Plugin{File: e.Name(), Size: info.Size(), Enabled: strings.HasSuffix(e.Name(), ".jar")})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].File) < strings.ToLower(out[j].File) })
	return out
}

func (m *Manager) Plugins(ctx context.Context, id string) (PluginList, error) {
	in, k, mc, err := m.pluginTarget(id)
	if err != nil {
		return PluginList{}, err
	}
	list := PluginList{PluginKind: k, Items: []Plugin{}, MinecraftVer: mc}
	if !k.Available {
		return list, nil
	}
	dir := filepath.Join(in.dir, k.Dir)
	if items := scanJars(dir); len(items) > 0 {
		list.Items = items
	} else {
		return list, nil
	}
	if err := identify(ctx, dir, list.Items, k.Loaders, mc); err != nil {
		list.LookupError = err.Error()
	}
	return list, nil
}

type mrInfo struct {
	found     bool
	projectID string
	versionID string
	version   string
	title     string
	slug      string
	icon      string
	latest    string
	at        time.Time
}

var (
	mrCacheMu sync.Mutex
	mrCache   = map[string]mrInfo{}
)

const mrCacheTTL = 15 * time.Minute

func lookupHashes(ctx context.Context, hashes []string, loaders []string, mc string) (map[string]mrInfo, error) {
	key := strings.Join(loaders, ",") + "|" + mc + "|"
	out := map[string]mrInfo{}
	var missing []string
	mrCacheMu.Lock()
	for _, h := range hashes {
		if c, ok := mrCache[key+h]; ok && time.Since(c.at) < mrCacheTTL {
			out[h] = c
		} else {
			missing = append(missing, h)
		}
	}
	mrCacheMu.Unlock()
	if len(missing) == 0 {
		return out, nil
	}
	var found map[string]mrVersion
	if err := mrDo(ctx, http.MethodPost, "/version_files", map[string]any{"hashes": missing, "algorithm": "sha1"}, &found); err != nil {
		return out, err
	}
	fresh := map[string]mrInfo{}
	var ids []string
	for _, h := range missing {
		v, ok := found[h]
		if !ok {
			fresh[h] = mrInfo{}
			continue
		}
		fresh[h] = mrInfo{found: true, projectID: v.ProjectID, versionID: v.ID, version: v.VersionNumber}
		ids = append(ids, v.ProjectID)
	}
	if len(ids) > 0 {
		var projects []mrProject
		if mrDo(ctx, http.MethodGet, "/projects?ids="+url.QueryEscape(quoteList(ids)), nil, &projects) == nil {
			pm := map[string]mrProject{}
			for _, p := range projects {
				pm[p.ID] = p
			}
			for h, i := range fresh {
				if p, ok := pm[i.projectID]; ok {
					i.title, i.slug, i.icon = p.Title, p.Slug, p.Icon
					fresh[h] = i
				}
			}
		}
		var updates map[string]mrVersion
		body := map[string]any{"hashes": missing, "algorithm": "sha1", "loaders": loaders, "game_versions": []string{mc}}
		if mrDo(ctx, http.MethodPost, "/version_files/update", body, &updates) == nil {
			for h, v := range updates {
				i, ok := fresh[h]
				if ok && i.found && v.ID != i.versionID && v.VersionNumber != i.version {
					i.latest = v.VersionNumber
					fresh[h] = i
				}
			}
		}
	}
	now := time.Now()
	mrCacheMu.Lock()
	for h, i := range fresh {
		i.at = now
		mrCache[key+h] = i
		out[h] = i
	}
	mrCacheMu.Unlock()
	return out, nil
}

func hashJars(dir string, items []Plugin) ([]string, map[string]int) {
	hashes := make([]string, 0, len(items))
	byHash := map[string]int{}
	for i, p := range items {
		h, err := fileSHA1(filepath.Join(dir, p.File))
		if err != nil {
			continue
		}
		hashes = append(hashes, h)
		byHash[h] = i
	}
	return hashes, byHash
}

func identify(ctx context.Context, dir string, items []Plugin, loaders []string, mc string) error {
	hashes, byHash := hashJars(dir, items)
	info, err := lookupHashes(ctx, hashes, loaders, mc)
	for h, i := range info {
		n, ok := byHash[h]
		if !ok || !i.found {
			continue
		}
		p := &items[n]
		p.ProjectID, p.Version, p.Managed = i.projectID, i.version, true
		p.Title, p.Slug, p.Icon, p.Latest = i.title, i.slug, i.icon, i.latest
	}
	return err
}

func (m *Manager) SearchPlugins(ctx context.Context, id, query string, offset int) (PluginSearch, error) {
	in, k, mc, err := m.pluginTarget(id)
	if err != nil {
		return PluginSearch{}, err
	}
	if !k.Available {
		return PluginSearch{}, badRequest("%s", k.Reason)
	}
	cats := make([]string, len(k.Loaders))
	for i, l := range k.Loaders {
		cats[i] = "categories:" + l
	}
	facets := [][]string{{"project_type:" + k.Type}, cats, {"versions:" + mc}, {"server_side:required", "server_side:optional"}}
	fb, _ := json.Marshal(facets)
	q := url.Values{}
	q.Set("query", query)
	q.Set("facets", string(fb))
	q.Set("limit", "20")
	q.Set("offset", strconv.Itoa(max(offset, 0)))
	if strings.TrimSpace(query) == "" {
		q.Set("index", "downloads")
	}
	var res PluginSearch
	if err := mrDo(ctx, http.MethodGet, "/search?"+q.Encode(), nil, &res); err != nil {
		return PluginSearch{}, err
	}
	if res.Hits == nil {
		res.Hits = []PluginHit{}
	}
	installed := installedProjects(ctx, filepath.Join(in.dir, k.Dir), k.Loaders, mc)
	for i := range res.Hits {
		res.Hits[i].Installed = installed[res.Hits[i].ProjectID] != ""
	}
	return res, nil
}

func installedProjects(ctx context.Context, dir string, loaders []string, mc string) map[string]string {
	out := map[string]string{}
	items := scanJars(dir)
	hashes, byHash := hashJars(dir, items)
	info, _ := lookupHashes(ctx, hashes, loaders, mc)
	for h, i := range info {
		if n, ok := byHash[h]; ok && i.found {
			out[i.projectID] = items[n].File
		}
	}
	return out
}

func (m *Manager) pluginJob(id, title string, fn func(ctx context.Context, in *Instance, k PluginKind, mc string, log func(string)) error) (*jobs.Job, error) {
	in, k, mc, err := m.pluginTarget(id)
	if err != nil {
		return nil, err
	}
	if !k.Available {
		return nil, badRequest("%s", k.Reason)
	}
	if !in.Config().Installed {
		return nil, conflict("server is not installed")
	}
	if err := in.beginTask(k.Kind + " install"); err != nil {
		return nil, err
	}
	return m.jobs.Start("plugins", id, title, func(j *jobs.Job) error {
		defer in.endTask()
		ctx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
		defer cancel()
		if err := fn(ctx, in, k, mc, j.Log); err != nil {
			return err
		}
		if in.View().State == StateRunning {
			j.Log("Restart the server to load the change.")
		}
		return nil
	}), nil
}

func (m *Manager) InstallPlugin(id, project string) (*jobs.Job, error) {
	if project == "" || strings.ContainsAny(project, "/?#&") {
		return nil, badRequest("invalid project")
	}
	return m.pluginJob(id, "Install "+project, func(ctx context.Context, in *Instance, k PluginKind, mc string, log func(string)) error {
		dir := filepath.Join(in.dir, k.Dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		have := installedProjects(ctx, dir, k.Loaders, mc)
		return installProject(ctx, dir, project, k, mc, have, 0, log)
	})
}

func bestVersion(ctx context.Context, project string, k PluginKind, mc string, log func(string)) (mrVersion, error) {
	base := "/project/" + url.PathEscape(project) + "/version?loaders=" + url.QueryEscape(quoteList(k.Loaders))
	var vs []mrVersion
	if err := mrDo(ctx, http.MethodGet, base+"&game_versions="+url.QueryEscape(quoteList([]string{mc})), nil, &vs); err != nil {
		return mrVersion{}, err
	}
	if len(vs) == 0 && k.Type == "plugin" {
		if err := mrDo(ctx, http.MethodGet, base, nil, &vs); err != nil {
			return mrVersion{}, err
		}
		if len(vs) > 0 {
			log(fmt.Sprintf("%s has no build marked for Minecraft %s, using its newest build. Plugins usually still work.", project, mc))
		}
	}
	if len(vs) == 0 || len(vs[0].Files) == 0 {
		return mrVersion{}, badRequest("%s has no %s for Minecraft %s", project, k.Kind, mc)
	}
	return vs[0], nil
}

func primaryFile(v mrVersion) mrFile {
	f := v.Files[0]
	for _, c := range v.Files {
		if c.Primary {
			f = c
		}
	}
	return f
}

func installProject(ctx context.Context, dir, project string, k PluginKind, mc string, have map[string]string, depth int, log func(string)) error {
	v, err := bestVersion(ctx, project, k, mc, log)
	if err != nil {
		return err
	}
	if old := have[v.ProjectID]; old != "" && depth > 0 {
		return nil
	}
	for _, d := range v.Dependencies {
		if d.Type != "required" || d.ProjectID == "" || have[d.ProjectID] != "" {
			continue
		}
		if depth >= 3 {
			log("Skipped a dependency nested too deeply: " + d.ProjectID)
			continue
		}
		log("Installing a required dependency...")
		if err := installProject(ctx, dir, d.ProjectID, k, mc, have, depth+1, log); err != nil {
			return fmt.Errorf("dependency: %w", err)
		}
	}
	f := primaryFile(v)
	name := filepath.Base(f.Filename)
	if !strings.HasSuffix(name, ".jar") || !validJarName(name) {
		return fmt.Errorf("Modrinth file %q is not a jar", f.Filename)
	}
	log(fmt.Sprintf("Downloading %s %s...", name, v.VersionNumber))
	if err := runtimes.Download(ctx, f.URL, filepath.Join(dir, name), &runtimes.Artifact{SHA1: f.Hashes.SHA1}, nil); err != nil {
		return err
	}
	if old := have[v.ProjectID]; old != "" && old != name {
		os.Remove(filepath.Join(dir, old))
		log("Removed the old " + old)
	}
	have[v.ProjectID] = name
	return nil
}

func (m *Manager) UpdatePlugins(id string, files []string) (*jobs.Job, error) {
	title := "Update all"
	if len(files) == 1 {
		title = "Update " + files[0]
	}
	return m.pluginJob(id, title, func(ctx context.Context, in *Instance, k PluginKind, mc string, log func(string)) error {
		dir := filepath.Join(in.dir, k.Dir)
		items := scanJars(dir)
		want := map[string]bool{}
		for _, f := range files {
			want[f] = true
		}
		var hashes []string
		byHash := map[string]string{}
		for _, p := range items {
			if !p.Enabled || (len(files) > 0 && !want[p.File]) {
				continue
			}
			if h, err := fileSHA1(filepath.Join(dir, p.File)); err == nil {
				hashes = append(hashes, h)
				byHash[h] = p.File
			}
		}
		if len(hashes) == 0 {
			return badRequest("nothing to update")
		}
		var updates map[string]mrVersion
		body := map[string]any{"hashes": hashes, "algorithm": "sha1", "loaders": k.Loaders, "game_versions": []string{mc}}
		if err := mrDo(ctx, http.MethodPost, "/version_files/update", body, &updates); err != nil {
			return err
		}
		n := 0
		for h, v := range updates {
			old := byHash[h]
			if old == "" || len(v.Files) == 0 {
				continue
			}
			f := primaryFile(v)
			if f.Hashes.SHA1 == h {
				continue
			}
			name := filepath.Base(f.Filename)
			if !strings.HasSuffix(name, ".jar") || !validJarName(name) {
				continue
			}
			log(fmt.Sprintf("Updating %s to %s...", old, v.VersionNumber))
			if err := runtimes.Download(ctx, f.URL, filepath.Join(dir, name), &runtimes.Artifact{SHA1: f.Hashes.SHA1}, nil); err != nil {
				return err
			}
			if name != old {
				os.Remove(filepath.Join(dir, old))
			}
			n++
		}
		if n == 0 {
			log("Everything is up to date.")
		} else {
			log(fmt.Sprintf("Updated %d.", n))
		}
		return nil
	})
}

func (m *Manager) SetPluginEnabled(id, file string, on bool) error {
	in, k, _, err := m.pluginTarget(id)
	if err != nil {
		return err
	}
	if !k.Available || !validJarName(file) {
		return badRequest("invalid file")
	}
	dir := filepath.Join(in.dir, k.Dir)
	base := strings.TrimSuffix(file, ".disabled")
	from, to := filepath.Join(dir, base+".disabled"), filepath.Join(dir, base)
	if !on {
		from, to = to, from
	}
	if _, err := os.Stat(from); err != nil {
		if _, err2 := os.Stat(to); err2 == nil {
			return nil
		}
		return &Error{404, "file not found"}
	}
	return os.Rename(from, to)
}

func (m *Manager) RemovePlugin(id, file string) error {
	in, k, _, err := m.pluginTarget(id)
	if err != nil {
		return err
	}
	if !k.Available || !validJarName(file) {
		return badRequest("invalid file")
	}
	if err := os.Remove(filepath.Join(in.dir, k.Dir, file)); err != nil {
		if os.IsNotExist(err) {
			return &Error{404, "file not found"}
		}
		return err
	}
	return nil
}
