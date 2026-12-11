package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRunPendingOrderRetryAndPersist(t *testing.T) {
	dir := t.TempDir()
	var ran []string
	fail := true
	steps := []Step{
		{ID: "a", Name: "A", Run: func(context.Context) error { ran = append(ran, "a"); return nil }},
		{ID: "b", Name: "B", Run: func(context.Context) error {
			ran = append(ran, "b")
			if fail {
				return errors.New("offline")
			}
			return nil
		}},
		{ID: "c", Name: "C", Run: func(context.Context) error { ran = append(ran, "c"); return nil }},
	}
	r := New(dir, steps)
	r.Logf = func(string, ...any) {}
	if r.RunPending(context.Background()) {
		t.Fatal("expected failure")
	}
	st := r.Status()
	if st.Done != 1 || st.Error == "" || len(st.Pending) != 2 {
		t.Fatalf("status %+v", st)
	}
	fail = false
	if !r.RunPending(context.Background()) {
		t.Fatal("expected success")
	}
	if got := len(ran); got != 4 || ran[0] != "a" || ran[1] != "b" || ran[2] != "b" || ran[3] != "c" {
		t.Fatalf("ran %v", ran)
	}
	ran = nil
	r2 := New(dir, steps)
	r2.Logf = r.Logf
	if !r2.RunPending(context.Background()) || len(ran) != 0 {
		t.Fatalf("reran %v", ran)
	}
	if st := r2.Status(); st.Done != 3 || st.Error != "" {
		t.Fatalf("status %+v", st)
	}
}

func TestFilesOnlyWritesChanges(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "x.conf")
	marker := filepath.Join(dir, "ran")
	step := Files([]string{"touch", marker}, File{Path: p, Content: "a=1\n"})
	if err := step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "a=1\n" {
		t.Fatalf("content %q", b)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("after command did not run")
	}
	os.Remove(marker)
	if err := step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("after command ran without a change")
	}
}
