package servers

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfflineUUID(t *testing.T) {
	cases := map[string]string{
		"Notch": "b50ad385-829d-3141-a216-7e7d7539ba7f",
	}
	for name, want := range cases {
		if got := offlineUUID(name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func TestFixPlayerUUIDsOffline(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "server.properties"), []byte("online-mode=false\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "whitelist.json"), []byte(`[{"uuid":"069a79f4-44e9-4726-a5be-fca90e38aaf5","name":"Notch"}]`), 0o644)
	os.WriteFile(filepath.Join(dir, "ops.json"), []byte(`[{"uuid":"069a79f4-44e9-4726-a5be-fca90e38aaf5","name":"Notch","level":3,"bypassesPlayerLimit":true}]`), 0o644)
	in := &Instance{dir: dir, console: newConsole()}
	in.fixPlayerUUIDs(context.Background())
	for _, f := range []string{"whitelist.json", "ops.json"} {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		var got []map[string]any
		json.Unmarshal(b, &got)
		if len(got) != 1 || got[0]["uuid"] != "b50ad385-829d-3141-a216-7e7d7539ba7f" {
			t.Fatalf("%s: %s", f, b)
		}
		if f == "ops.json" && (got[0]["level"] != float64(3) || got[0]["bypassesPlayerLimit"] != true) {
			t.Fatalf("ops fields lost: %s", b)
		}
	}
	if !strings.Contains(string(mustRead(t, filepath.Join(dir, "whitelist.json"))), "Notch") {
		t.Fatal("name lost")
	}
}

func mustRead(t *testing.T, p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
