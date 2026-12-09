package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.5.0", "0.4.0", 1},
		{"0.4.0", "0.4.0", 0},
		{"0.4.10", "0.4.9", 1},
		{"1.0.0", "0.9.9", 1},
		{"0.5.0-beta.1", "0.4.0", 1},
		{"0.5.0-beta.1", "0.5.0", -1},
		{"0.5.0-beta.2", "0.5.0-beta.1", 1},
		{"0.5.0-beta.10", "0.5.0-beta.9", 1},
		{"0.5.0-rc.1", "0.5.0-beta.3", 1},
		{"v0.5.0", "0.5.0", 0},
	}
	for _, c := range cases {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%s, %s) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func fakeGitHub(t *testing.T, bin []byte, sum string) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases":
			fmt.Fprintf(w, `[
{"tag_name":"v0.6.0-beta.1","prerelease":true,"assets":[]},
{"tag_name":"v0.5.0","body":"notes","assets":[{"name":"blockhostd-linux-amd64","browser_download_url":"%[1]s/bin"},{"name":"SHA256SUMS","browser_download_url":"%[1]s/sums"}]},
{"tag_name":"v0.4.0","assets":[]},
{"tag_name":"v9.9.9","draft":true,"assets":[]}]`, srv.URL)
		case "/bin":
			w.Write(bin)
		case "/sums":
			fmt.Fprintf(w, "%s  blockhostd-linux-amd64\n", sum)
		default:
			http.NotFound(w, r)
		}
	}))
	return srv
}

func newTest(t *testing.T, srv *httptest.Server) (*Updater, string) {
	dir := t.TempDir()
	u := New("0.4.0", dir)
	u.API = srv.URL + "/releases"
	u.Client = srv.Client()
	target := filepath.Join(dir, "blockhostd")
	os.WriteFile(target, []byte("old"), 0o755)
	u.Targets = []Target{{Asset: "blockhostd-linux-amd64", Path: target}, {Asset: "blockhost-ui-linux-amd64", Path: filepath.Join(dir, "missing")}}
	u.CanRun = func() bool { return true }
	return u, target
}

func TestCheckAndApply(t *testing.T) {
	bin := []byte("new binary")
	h := sha256.Sum256(bin)
	srv := fakeGitHub(t, bin, hex.EncodeToString(h[:]))
	defer srv.Close()
	u, target := newTest(t, srv)
	st := u.Check(context.Background())
	if st.Error != "" || st.Latest == nil || st.Latest.Version != "0.5.0" || !st.Available {
		t.Fatalf("status %+v", st)
	}
	if err := u.SetBeta(true); err != nil {
		t.Fatal(err)
	}
	if st := u.Check(context.Background()); st.Latest.Version != "0.6.0-beta.1" {
		t.Fatalf("beta status %+v", st)
	}
	u.SetBeta(false)
	if err := u.Apply(context.Background(), func(string) {}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(target)
	if string(b) != "new binary" {
		t.Fatalf("target has %q", b)
	}
}

func TestBadChecksum(t *testing.T) {
	srv := fakeGitHub(t, []byte("tampered"), "0000000000000000000000000000000000000000000000000000000000000000")
	defer srv.Close()
	u, target := newTest(t, srv)
	if err := u.Apply(context.Background(), func(string) {}); err == nil {
		t.Fatal("expected checksum error")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "old" {
		t.Fatalf("target changed to %q", b)
	}
	if _, err := os.Stat(target + ".new"); err == nil {
		t.Fatal("temp file left behind")
	}
}
