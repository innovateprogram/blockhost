package ddns

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type fake struct {
	mu   sync.Mutex
	seen []string
	cf   map[string]string
}

func (f *fake) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r.Method+" "+r.URL.String())
	f.mu.Unlock()
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/duck":
		if q.Get("token") == "good" && q.Get("domains") == "myserver" && q.Get("ip") == "203.0.113.7" {
			io.WriteString(w, "OK")
		} else {
			io.WriteString(w, "KO")
		}
	case r.URL.Path == "/nic/update":
		u, p, _ := r.BasicAuth()
		if u != "me" || p != "pw" {
			io.WriteString(w, "badauth")
			return
		}
		io.WriteString(w, "good "+q.Get("myip"))
	case strings.HasPrefix(r.URL.Path, "/cf/zones/z1/dns_records") && r.Method == http.MethodGet:
		if c, ok := f.cf["content"]; ok {
			io.WriteString(w, `{"success":true,"result":[{"id":"r1","content":"`+c+`"}]}`)
		} else {
			io.WriteString(w, `{"success":true,"result":[]}`)
		}
	case strings.HasPrefix(r.URL.Path, "/cf/zones/z1/dns_records"):
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.cf["content"] = body["content"].(string)
		io.WriteString(w, `{"success":true,"result":{}}`)
	case r.URL.Path == "/cf/zones":
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"success":false,"errors":[{"message":"Invalid API Token"}]}`)
			return
		}
		io.WriteString(w, `{"success":true,"result":[{"id":"z1"}]}`)
	case r.URL.Path == "/custom":
		io.WriteString(w, "fine")
	default:
		http.NotFound(w, r)
	}
}

func setup(t *testing.T) (*Service, *fake) {
	f := &fake{cf: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	s := New(t.TempDir())
	s.Client = srv.Client()
	s.Endpoint["duckdns"] = srv.URL + "/duck"
	s.Endpoint["noip"] = srv.URL + "/nic/update"
	s.Endpoint["cloudflare"] = srv.URL + "/cf"
	s.PublicIP = func(context.Context) (string, error) { return "203.0.113.7", nil }
	return s, f
}

func TestDuckDNS(t *testing.T) {
	s, _ := setup(t)
	if _, err := s.Set(Config{Provider: "duckdns", Domain: "MyServer.duckdns.org"}); err == nil {
		t.Fatal("missing token accepted")
	}
	st, err := s.Set(Config{Provider: "duckdns", Domain: "myserver", Token: "good"})
	if err != nil {
		t.Fatal(err)
	}
	if st.HasToken != true || st.Address != "myserver.duckdns.org" {
		t.Fatalf("%+v", st)
	}
	if st := s.Sync(context.Background(), false); st.State != "ok" || st.IP != "203.0.113.7" {
		t.Fatalf("%+v", st)
	}
	if st, _ := s.Set(Config{Provider: "duckdns", Domain: "myserver"}); !st.HasToken {
		t.Fatal("token not kept")
	}
	s.Set(Config{Provider: "duckdns", Domain: "myserver", Token: "bad"})
	if st := s.Sync(context.Background(), true); st.State != "failed" || st.Error == "" {
		t.Fatalf("%+v", st)
	}
	s2 := New(s.file[:strings.LastIndex(s.file, "/")])
	if s2.Status().Provider != "duckdns" {
		t.Fatal("config not saved")
	}
}

func TestDynDNS(t *testing.T) {
	s, f := setup(t)
	s.Set(Config{Provider: "noip", Domain: "a.ddns.net", Username: "me", Token: "pw"})
	if st := s.Sync(context.Background(), false); st.State != "ok" {
		t.Fatalf("%+v", st)
	}
	if !strings.Contains(strings.Join(f.seen, " "), "myip=203.0.113.7") {
		t.Fatal(f.seen)
	}
	s.Set(Config{Provider: "noip", Domain: "a.ddns.net", Username: "me", Token: "wrong"})
	if st := s.Sync(context.Background(), false); !strings.Contains(st.Error, "wrong username") {
		t.Fatalf("%+v", st)
	}
}

func TestCloudflare(t *testing.T) {
	s, f := setup(t)
	s.Set(Config{Provider: "cloudflare", Domain: "mc.example.com", Zone: "example.com", Token: "tok"})
	if st := s.Sync(context.Background(), false); st.State != "ok" || f.cf["content"] != "203.0.113.7" {
		t.Fatalf("%+v %v", st, f.cf)
	}
	f.cf["content"] = "198.51.100.1"
	if st := s.Sync(context.Background(), true); st.State != "ok" || f.cf["content"] != "203.0.113.7" || st.Message != "Cloudflare record updated." {
		t.Fatalf("%+v %v", st, f.cf)
	}
	s.Set(Config{Provider: "cloudflare", Domain: "mc.example.com", Zone: "example.com", Token: "nope"})
	if st := s.Sync(context.Background(), false); !strings.Contains(st.Error, "Invalid API Token") {
		t.Fatalf("%+v", st)
	}
}

func TestCustomAndSslip(t *testing.T) {
	s, f := setup(t)
	base := strings.TrimSuffix(s.Endpoint["duckdns"], "/duck")
	st, err := s.Set(Config{Provider: "custom", URL: base + "/custom?ip={ip}", Domain: "mc.example.com"})
	if err != nil || st.URL != "" || !st.HasToken {
		t.Fatalf("%+v %v", st, err)
	}
	if st := s.Sync(context.Background(), false); st.State != "ok" || !strings.Contains(strings.Join(f.seen, " "), "/custom?ip=203.0.113.7") {
		t.Fatalf("%+v %v", st, f.seen)
	}
	s.Set(Config{Provider: "sslip"})
	if st := s.Sync(context.Background(), false); st.Address != "203-0-113-7.sslip.io" || st.State != "ok" {
		t.Fatalf("%+v", st)
	}
	if _, err := s.Set(Config{Provider: "custom", URL: "ftp://x", Domain: "a"}); err == nil {
		t.Fatal("bad url accepted")
	}
	if st, _ := s.Set(Config{}); st.State != "off" {
		t.Fatalf("%+v", st)
	}
}

func TestDyndnsResult(t *testing.T) {
	for body, ok := range map[string]bool{"good 1.2.3.4": true, "nochg 1.2.3.4": true, "nohost": false, "badauth": false, "911": false, "": false} {
		if _, err := dyndnsResult(body); (err == nil) != ok {
			t.Fatalf("%q: %v", body, err)
		}
	}
}
