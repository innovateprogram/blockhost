package runtimes

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const mojangManifest = "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"

type mojangEntry struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	URL  string `json:"url"`
	SHA1 string `json:"sha1"`
}

type mojangVersion struct {
	JavaVersion *struct {
		MajorVersion int `json:"majorVersion"`
	} `json:"javaVersion"`
	Downloads map[string]struct {
		SHA1 string `json:"sha1"`
		Size int64  `json:"size"`
		URL  string `json:"url"`
	} `json:"downloads"`
}

type mojang struct {
	mu      sync.Mutex
	at      time.Time
	entries []mojangEntry
}

func newMojang() *mojang {
	return &mojang{}
}

func (m *mojang) manifest(ctx context.Context) ([]mojangEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.entries != nil && time.Since(m.at) < 10*time.Minute {
		return m.entries, nil
	}
	var doc struct {
		Versions []mojangEntry `json:"versions"`
	}
	if err := getJSON(ctx, mojangManifest, &doc); err != nil {
		if m.entries != nil {
			return m.entries, nil
		}
		return nil, err
	}
	m.entries = doc.Versions
	m.at = time.Now()
	return m.entries, nil
}

func (m *mojang) version(ctx context.Context, id string) (*mojangVersion, error) {
	entries, err := m.manifest(ctx)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.ID == id {
			var v mojangVersion
			if err := getJSON(ctx, e.URL, &v); err != nil {
				return nil, err
			}
			return &v, nil
		}
	}
	return nil, fmt.Errorf("unknown Minecraft version %q", id)
}

func (m *mojang) javaMajor(ctx context.Context, id string) (int, error) {
	v, err := m.version(ctx, id)
	if err != nil {
		return 0, err
	}
	if v.JavaVersion == nil || v.JavaVersion.MajorVersion == 0 {
		return 8, nil
	}
	return v.JavaVersion.MajorVersion, nil
}

type Vanilla struct {
	mojang *mojang
}

func (v *Vanilla) Versions(ctx context.Context) ([]Version, error) {
	entries, err := v.mojang.manifest(ctx)
	if err != nil {
		return nil, err
	}
	out := []Version{}
	for _, e := range entries {
		if e.Type != "release" && e.Type != "snapshot" {
			continue
		}
		out = append(out, Version{ID: e.ID, Stable: e.Type == "release"})
		if e.ID == "1.2.5" {
			break
		}
	}
	return out, nil
}

func (v *Vanilla) Resolve(ctx context.Context, version string) (*Artifact, error) {
	mv, err := v.mojang.version(ctx, version)
	if err != nil {
		return nil, err
	}
	srv, ok := mv.Downloads["server"]
	if !ok || srv.URL == "" {
		return nil, fmt.Errorf("Minecraft %s has no server download", version)
	}
	java := 8
	if mv.JavaVersion != nil && mv.JavaVersion.MajorVersion > 0 {
		java = mv.JavaVersion.MajorVersion
	}
	return &Artifact{URL: srv.URL, SHA1: srv.SHA1, JavaMajor: java}, nil
}
