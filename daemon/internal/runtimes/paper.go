package runtimes

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

const paperAPI = "https://fill.papermc.io/v3/projects/paper"

type paperVersion struct {
	Version struct {
		ID   string `json:"id"`
		Java struct {
			Version struct {
				Minimum int `json:"minimum"`
			} `json:"version"`
			Flags struct {
				Recommended []string `json:"recommended"`
			} `json:"flags"`
		} `json:"java"`
	} `json:"version"`
}

type Paper struct {
	list *cached
}

func newPaper() *Paper {
	p := &Paper{}
	p.list = &cached{fetchFn: p.fetch}
	return p
}

func (p *Paper) fetch(ctx context.Context) ([]Version, error) {
	var doc struct {
		Versions []paperVersion `json:"versions"`
	}
	if err := getJSON(ctx, paperAPI+"/versions", &doc); err != nil {
		return nil, err
	}
	out := []Version{}
	for _, v := range doc.Versions {
		id := v.Version.ID
		out = append(out, Version{ID: id, Stable: !strings.Contains(id, "-")})
	}
	return out, nil
}

func (p *Paper) Versions(ctx context.Context) ([]Version, error) {
	return p.list.get(ctx)
}

func (p *Paper) Resolve(ctx context.Context, version string) (*Artifact, error) {
	base := paperAPI + "/versions/" + url.PathEscape(version)
	var meta paperVersion
	if err := getJSON(ctx, base, &meta); err != nil {
		return nil, err
	}
	var build struct {
		ID        int `json:"id"`
		Downloads map[string]struct {
			Name      string `json:"name"`
			Checksums struct {
				SHA256 string `json:"sha256"`
			} `json:"checksums"`
			URL string `json:"url"`
		} `json:"downloads"`
	}
	if err := getJSON(ctx, base+"/builds/latest", &build); err != nil {
		return nil, err
	}
	d, ok := build.Downloads["server:default"]
	if !ok || d.URL == "" {
		return nil, fmt.Errorf("Paper %s has no server download", version)
	}
	java := meta.Version.Java.Version.Minimum
	if java == 0 {
		java = 21
	}
	return &Artifact{URL: d.URL, SHA256: d.Checksums.SHA256, JavaMajor: java, JVMFlags: meta.Version.Java.Flags.Recommended}, nil
}
