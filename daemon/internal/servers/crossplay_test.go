package servers

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const geyserSample = `# Geyser config
bedrock:
  # The IP address that will listen for connections.
  address: 0.0.0.0
  # The port that will listen for connections
  port: 19132
  clone-remote-port: false
remote:
  address: auto
  port: 25565
  auth-type: floodgate
`

func TestSetGeyserPort(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yml")
	os.WriteFile(p, []byte(geyserSample), 0o644)
	if err := setGeyserPort(p, 19140); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	if !strings.Contains(s, "  port: 19140\n  clone-remote-port") || !strings.Contains(s, "  port: 25565") {
		t.Fatalf("config:\n%s", s)
	}
}

func TestWriteGeyserConfig(t *testing.T) {
	dir := t.TempDir()
	if err := writeGeyserConfig(dir, "paper", 19133); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "plugins", "Geyser-Spigot", "config.yml"))
	if err != nil || !strings.Contains(string(b), "port: 19133") || !strings.Contains(string(b), "auth-type: floodgate") {
		t.Fatalf("%v %s", err, b)
	}
	if err := writeGeyserConfig(dir, "paper", 19150); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "plugins", "Geyser-Spigot", "config.yml"))
	if !strings.Contains(string(b), "port: 19150") {
		t.Fatalf("%s", b)
	}
}

func TestDownloadGeyserMC(t *testing.T) {
	jar := []byte("fake jar")
	h := sha256.Sum256(jar)
	sum := hex.EncodeToString(h[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/builds/latest"):
			fmt.Fprintf(w, `{"version":"2.9.0","build":900,"downloads":{"spigot":{"name":"Geyser-Spigot.jar","sha256":"%s"}}}`, sum)
		case strings.HasSuffix(r.URL.Path, "/downloads/spigot"):
			w.Write(jar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := GeyserAPI
	GeyserAPI = srv.URL
	defer func() { GeyserAPI = old }()
	dir := t.TempDir()
	dest := filepath.Join(dir, "plugins", "Geyser-spigot.jar")
	os.MkdirAll(filepath.Dir(dest), 0o755)
	if err := downloadGeyserMC(context.Background(), "geyser", "spigot", dest, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if err := downloadGeyserMC(context.Background(), "geyser", "fabric", dest, func(string) {}); err == nil {
		t.Fatal("missing platform accepted")
	}
	os.WriteFile(filepath.Join(dir, "plugins", "floodgate-spigot.jar"), nil, 0o644)
	if !crossplayInstalled(dir, "paper") {
		t.Fatal("not detected")
	}
}

func TestDownloadModrinthFabric(t *testing.T) {
	jar := []byte("fake floodgate")
	h := sha1.Sum(jar)
	sum := hex.EncodeToString(h[:])
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/project/floodgate/version":
			if r.URL.Query().Get("game_versions") != `["26.2"]` || r.URL.Query().Get("loaders") != `["fabric"]` {
				w.Write([]byte("[]"))
				return
			}
			fmt.Fprintf(w, `[{"version_number":"2.2.6-b67","files":[{"url":"%s/f.jar","filename":"Floodgate-Fabric-2.2.6-b67.jar","primary":true,"hashes":{"sha1":"%s"}}]}]`, srv.URL, sum)
		case r.URL.Path == "/f.jar":
			w.Write(jar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := ModrinthAPI
	ModrinthAPI = srv.URL
	defer func() { ModrinthAPI = old }()
	dir := t.TempDir()
	dest := filepath.Join(dir, "mods", "Floodgate-Fabric.jar")
	os.MkdirAll(filepath.Dir(dest), 0o755)
	if err := downloadModrinth(context.Background(), "floodgate", "Floodgate", "fabric", "26.2", dest, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != string(jar) {
		t.Fatalf("got %q", b)
	}
	err := downloadModrinth(context.Background(), "floodgate", "Floodgate", "fabric", "1.8.9", dest, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "Minecraft 1.8.9") {
		t.Fatalf("err %v", err)
	}
	os.WriteFile(filepath.Join(dir, "mods", "Geyser-Fabric.jar"), nil, 0o644)
	if !crossplayInstalled(dir, "fabric") {
		t.Fatal("not detected")
	}
}
