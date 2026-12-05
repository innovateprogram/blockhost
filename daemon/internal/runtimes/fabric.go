package runtimes

import (
	"context"
	"errors"
	"fmt"
	"net/url"
)

const fabricMeta = "https://meta.fabricmc.net/v2"

type fabricItem struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
}

type Fabric struct {
	mojang *mojang
	list   *cached
}

func newFabric(m *mojang) *Fabric {
	f := &Fabric{mojang: m}
	f.list = &cached{fetchFn: f.fetch}
	return f
}

func (f *Fabric) fetch(ctx context.Context) ([]Version, error) {
	var items []fabricItem
	if err := getJSON(ctx, fabricMeta+"/versions/game", &items); err != nil {
		return nil, err
	}
	out := make([]Version, 0, len(items))
	for _, it := range items {
		out = append(out, Version{ID: it.Version, Stable: it.Stable})
	}
	return out, nil
}

func (f *Fabric) Versions(ctx context.Context) ([]Version, error) {
	return f.list.get(ctx)
}

func latestStable(ctx context.Context, path string) (string, error) {
	var items []fabricItem
	if err := getJSON(ctx, fabricMeta+path, &items); err != nil {
		return "", err
	}
	for _, it := range items {
		if it.Stable {
			return it.Version, nil
		}
	}
	if len(items) > 0 {
		return items[0].Version, nil
	}
	return "", errors.New("no Fabric " + path + " found")
}

func (f *Fabric) Resolve(ctx context.Context, version string) (*Artifact, error) {
	loader, err := latestStable(ctx, "/versions/loader")
	if err != nil {
		return nil, err
	}
	installer, err := latestStable(ctx, "/versions/installer")
	if err != nil {
		return nil, err
	}
	java, err := f.mojang.javaMajor(ctx, version)
	if err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/versions/loader/%s/%s/%s/server/jar", fabricMeta, url.PathEscape(version), url.PathEscape(loader), url.PathEscape(installer))
	return &Artifact{URL: u, JavaMajor: java}, nil
}
