package servers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sum1(b []byte) string {
	h := sha1.Sum(b)
	return hex.EncodeToString(h[:])
}

func fakeModrinth(t *testing.T) (*httptest.Server, map[string][]byte) {
	files := map[string][]byte{
		"/f/lib-1.0.jar":  []byte("lib 1.0"),
		"/f/main-2.0.jar": []byte("main 2.0"),
		"/f/old-1.0.jar":  []byte("main 1.0"),
	}
	var srv *httptest.Server
	ver := func(id, project, num, file string, deps ...string) map[string]any {
		d := []map[string]string{}
		for _, p := range deps {
			d = append(d, map[string]string{"project_id": p, "dependency_type": "required"})
		}
		return map[string]any{"id": id, "project_id": project, "version_number": num, "dependencies": d,
			"files": []map[string]any{{"url": srv.URL + "/f/" + file, "filename": file, "primary": true, "hashes": map[string]string{"sha1": sum1(files["/f/"+file])}}}}
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		switch {
		case strings.HasPrefix(r.URL.Path, "/f/"):
			w.Write(files[r.URL.Path])
		case r.URL.Path == "/project/main/version":
			if !strings.Contains(r.URL.Query().Get("loaders"), "paper") {
				t.Errorf("loaders %q", r.URL.Query().Get("loaders"))
			}
			enc.Encode([]any{ver("v2", "P-main", "2.0", "main-2.0.jar", "P-lib")})
		case r.URL.Path == "/project/P-lib/version":
			if r.URL.Query().Get("game_versions") != "" {
				enc.Encode([]any{})
				return
			}
			enc.Encode([]any{ver("l1", "P-lib", "1.0", "lib-1.0.jar")})
		case r.URL.Path == "/version_files":
			var body struct{ Hashes []string }
			json.NewDecoder(r.Body).Decode(&body)
			out := map[string]any{}
			for _, h := range body.Hashes {
				if h == sum1(files["/f/old-1.0.jar"]) {
					out[h] = ver("v1", "P-main", "1.0", "old-1.0.jar")
				}
			}
			enc.Encode(out)
		case r.URL.Path == "/version_files/update":
			var body struct{ Hashes []string }
			json.NewDecoder(r.Body).Decode(&body)
			out := map[string]any{}
			for _, h := range body.Hashes {
				if h == sum1(files["/f/old-1.0.jar"]) {
					out[h] = ver("v2", "P-main", "2.0", "main-2.0.jar", "P-lib")
				}
			}
			enc.Encode(out)
		case r.URL.Path == "/projects":
			enc.Encode([]map[string]string{{"id": "P-main", "slug": "main", "title": "Main Plugin"}})
		default:
			http.NotFound(w, r)
		}
	}))
	old := ModrinthAPI
	ModrinthAPI = srv.URL
	mrCacheMu.Lock()
	mrCache = map[string]mrInfo{}
	mrCacheMu.Unlock()
	t.Cleanup(func() { ModrinthAPI = old; srv.Close() })
	return srv, files
}

func TestInstallWithDependency(t *testing.T) {
	fakeModrinth(t)
	dir := t.TempDir()
	var logs []string
	k := pluginKind("paper")
	err := installProject(context.Background(), dir, "main", k, "1.21.4", map[string]string{}, 0, func(s string) { logs = append(logs, s) })
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"main-2.0.jar", "lib-1.0.jar"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("%s missing: %v", f, err)
		}
	}
	if !strings.Contains(strings.Join(logs, "\n"), "no build marked") {
		t.Fatalf("logs %v", logs)
	}
}

func TestIdentifyAndUpdate(t *testing.T) {
	_, files := fakeModrinth(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "old-1.0.jar"), files["/f/old-1.0.jar"], 0o644)
	os.WriteFile(filepath.Join(dir, "custom.jar"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(dir, "off.jar.disabled"), []byte("off"), 0o644)
	os.WriteFile(filepath.Join(dir, ".download-123"), []byte("x"), 0o644)
	items := scanJars(dir)
	if len(items) != 3 || items[1].Enabled || items[1].File != "off.jar.disabled" {
		t.Fatalf("%+v", items)
	}
	if err := identify(context.Background(), dir, items, []string{"paper"}, "1.21.4"); err != nil {
		t.Fatal(err)
	}
	var main Plugin
	for _, p := range items {
		if p.File == "old-1.0.jar" {
			main = p
		}
	}
	if main.Title != "Main Plugin" || main.Version != "1.0" || main.Latest != "2.0" {
		t.Fatalf("%+v", main)
	}
	have := installedProjects(context.Background(), dir, []string{"paper"}, "1.21.4")
	if have["P-main"] != "old-1.0.jar" {
		t.Fatalf("%v", have)
	}
	if err := installProject(context.Background(), dir, "main", pluginKind("paper"), "1.21.4", have, 0, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old-1.0.jar")); !os.IsNotExist(err) {
		t.Fatal("old jar kept")
	}
}

func TestValidJarName(t *testing.T) {
	for name, ok := range map[string]bool{"a.jar": true, "a.jar.disabled": true, "../a.jar": false, ".x.jar": false, "a.zip": false, "": false, "x/a.jar": false} {
		if validJarName(name) != ok {
			t.Errorf("%q", name)
		}
	}
	if pluginKind("vanilla").Available || !pluginKind("fabric").Available {
		t.Fatal(fmt.Sprint(pluginKind("vanilla")))
	}
}
