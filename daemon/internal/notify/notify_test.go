package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func start(t *testing.T, fails int32) (*Service, chan message) {
	t.Helper()
	got := make(chan message, 16)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) <= fails {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var m message
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Error(err)
		}
		got <- m
	}))
	t.Cleanup(srv.Close)
	s := New(t.TempDir())
	s.Host = "ab12"
	s.Waits = []time.Duration{time.Millisecond, time.Millisecond}
	on := true
	if _, err := s.Set(Change{Enabled: &on, Server: &srv.URL}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go s.Run(ctx)
	return s, got
}

func wait(t *testing.T, ch chan message) message {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no alert arrived")
	}
	return message{}
}

func none(t *testing.T, ch chan message) {
	t.Helper()
	select {
	case m := <-ch:
		t.Fatalf("unexpected alert %+v", m)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSendRetriesAndLinks(t *testing.T) {
	s, got := start(t, 2)
	s.Send(Alert{Kind: Crash, Server: "3f9a1c07", Title: "Survival crashed", Text: "exit code 1"})
	m := wait(t, got)
	if m.Title != "Survival crashed" || m.Message != "exit code 1" || m.Priority != 5 {
		t.Fatalf("%+v", m)
	}
	if m.Click != "blockhost://server/3f9a1c07?host=ab12" {
		t.Fatal(m.Click)
	}
	if m.Topic != s.Status().Topic || len(m.Topic) < 40 {
		t.Fatal(m.Topic)
	}
}

func TestFilters(t *testing.T) {
	s, got := start(t, 0)
	s.Send(Alert{Kind: Join, Server: "a", Title: "Steve joined"})
	none(t, got)
	if _, err := s.Set(Change{Kinds: map[string]bool{Join: true, State: false}}); err != nil {
		t.Fatal(err)
	}
	s.Send(Alert{Kind: Join, Server: "a", Title: "Steve joined"})
	wait(t, got)
	s.Send(Alert{Kind: Join, Server: "a", Title: "Steve joined"})
	s.Send(Alert{Kind: State, Server: "a", Title: "Started"})
	none(t, got)
	off := false
	s.Set(Change{Enabled: &off})
	s.Send(Alert{Kind: Crash, Server: "a", Title: "Crashed"})
	none(t, got)
}

func TestSettingsPersist(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if st := s.Status(); st.Enabled || st.Topic != "" || st.Server != DefaultServer || len(st.Kinds) != len(kinds) {
		t.Fatalf("%+v", st)
	}
	on := true
	st, err := s.Set(Change{Enabled: &on, Kinds: map[string]bool{Crash: false}})
	if err != nil {
		t.Fatal(err)
	}
	again := New(dir).Status()
	if !again.Enabled || again.Topic != st.Topic || again.Kinds[0].On {
		t.Fatalf("%+v", again)
	}
	fi, err := os.Stat(s.path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi.Mode(), err)
	}
	next, err := s.Set(Change{NewTopic: true})
	if err != nil || next.Topic == st.Topic {
		t.Fatal("the channel did not change", err)
	}
	for _, bad := range []string{"ftp://x", "https://", "https://u:p@x", "https://x/?a=1"} {
		if _, err := s.Set(Change{Server: &bad}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if _, err := s.Set(Change{Kinds: map[string]bool{"nope": true}}); err == nil {
		t.Error("unknown alert type was accepted")
	}
}

func TestNewVersionOnce(t *testing.T) {
	s, got := start(t, 0)
	s.NewVersion("9.9.9")
	if m := wait(t, got); !strings.Contains(m.Title, "9.9.9") {
		t.Fatal(m.Title)
	}
	s.recent = map[string]time.Time{}
	s.NewVersion("9.9.9")
	none(t, got)
}

func TestLevels(t *testing.T) {
	l := level{high: 95, low: 88, need: 3}
	var fired int
	for _, v := range []float64{96, 96, 90, 96, 96, 96, 97, 90, 96, 96, 96, 80, 96, 96, 96} {
		if l.step(v) {
			fired++
		}
	}
	if fired != 2 {
		t.Fatalf("fired %d times", fired)
	}
}
