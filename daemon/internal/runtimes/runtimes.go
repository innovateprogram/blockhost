package runtimes

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const UserAgent = "BlockHost/0.1"

type Version struct {
	ID     string `json:"id"`
	Stable bool   `json:"stable"`
}

type Artifact struct {
	URL       string
	SHA1      string
	SHA256    string
	JavaMajor int
}

type Provider interface {
	Versions(ctx context.Context) ([]Version, error)
	Resolve(ctx context.Context, version string) (*Artifact, error)
}

var client = &http.Client{Timeout: 30 * time.Second}

var downloadClient = &http.Client{}

func GetJSON(ctx context.Context, url string, v any) error {
	return getJSON(ctx, url, v)
}

func getJSON(ctx context.Context, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

type cached struct {
	mu      sync.Mutex
	at      time.Time
	value   []Version
	fetchFn func(ctx context.Context) ([]Version, error)
}

func (c *cached) get(ctx context.Context) ([]Version, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.value != nil && time.Since(c.at) < 10*time.Minute {
		return c.value, nil
	}
	v, err := c.fetchFn(ctx)
	if err != nil {
		if c.value != nil {
			return c.value, nil
		}
		return nil, err
	}
	c.value = v
	c.at = time.Now()
	return v, nil
}

type Progress func(done, total int64)

func Download(ctx context.Context, url, dest string, a *Artifact, progress Progress) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := downloadClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	var h hash.Hash
	var want string
	if a != nil && a.SHA256 != "" {
		h, want = sha256.New(), a.SHA256
	} else if a != nil && a.SHA1 != "" {
		h, want = sha1.New(), a.SHA1
	}
	var w io.Writer = tmp
	if h != nil {
		w = io.MultiWriter(tmp, h)
	}
	pr := &progressReader{r: resp.Body, total: resp.ContentLength, fn: progress}
	if _, err := io.Copy(w, pr); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if h != nil {
		if got := hex.EncodeToString(h.Sum(nil)); got != want {
			return fmt.Errorf("checksum mismatch for %s", filepath.Base(dest))
		}
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

type progressReader struct {
	r     io.Reader
	done  int64
	total int64
	last  time.Time
	fn    Progress
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.fn != nil && (time.Since(p.last) > time.Second || err == io.EOF) {
		p.last = time.Now()
		p.fn(p.done, p.total)
	}
	return n, err
}

func All() map[string]Provider {
	m := newMojang()
	return map[string]Provider{
		"vanilla": &Vanilla{mojang: m},
		"paper":   newPaper(),
		"fabric":  newFabric(m),
	}
}
