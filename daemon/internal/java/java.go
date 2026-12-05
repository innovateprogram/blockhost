package java

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"blockhost/daemon/internal/runtimes"
)

var known = []int{8, 11, 17, 21, 25}

type Manager struct {
	dir   string
	mu    sync.Mutex
	locks map[int]*sync.Mutex
}

func NewManager(dir string) *Manager {
	return &Manager{dir: dir, locks: map[int]*sync.Mutex{}}
}

func (m *Manager) lock(major int) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.locks[major]
	if !ok {
		l = &sync.Mutex{}
		m.locks[major] = l
	}
	return l
}

func (m *Manager) binary(major int) string {
	return filepath.Join(m.dir, fmt.Sprint(major), "bin", "java")
}

func candidates(major int) []int {
	out := []int{major}
	for _, k := range known {
		if k > major {
			out = append(out, k)
		}
	}
	return out
}

func (m *Manager) Installed(major int) (string, bool) {
	for _, c := range candidates(major) {
		b := m.binary(c)
		if _, err := os.Stat(b); err == nil {
			return b, true
		}
	}
	return "", false
}

func arch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "arm64":
		return "aarch64"
	default:
		return runtime.GOARCH
	}
}

func (m *Manager) Ensure(ctx context.Context, major int, log func(string)) (string, error) {
	if b, ok := m.Installed(major); ok {
		return b, nil
	}
	var lastErr error
	for _, c := range candidates(major) {
		l := m.lock(c)
		l.Lock()
		b, err := m.install(ctx, c, log)
		l.Unlock()
		if err == nil {
			return b, nil
		}
		if errors.Is(err, errNotAvailable) {
			lastErr = err
			continue
		}
		return "", err
	}
	return "", fmt.Errorf("no Java runtime available for Java %d: %w", major, lastErr)
}

var errNotAvailable = errors.New("not available")

func (m *Manager) install(ctx context.Context, major int, log func(string)) (string, error) {
	bin := m.binary(major)
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	url := fmt.Sprintf("https://api.adoptium.net/v3/binary/latest/%d/ga/linux/%s/jre/hotspot/normal/eclipse", major, arch())
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", runtimes.UserAgent)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("Temurin %d JRE %w", major, errNotAvailable)
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return "", err
	}
	archive := filepath.Join(m.dir, fmt.Sprintf(".jre-%d.tar.gz", major))
	defer os.Remove(archive)
	log(fmt.Sprintf("Downloading Java %d (Eclipse Temurin JRE)...", major))
	if err := runtimes.Download(ctx, url, archive, nil, progressLogger(log)); err != nil {
		return "", err
	}
	log(fmt.Sprintf("Extracting Java %d...", major))
	tmp, err := os.MkdirTemp(m.dir, ".extract-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := extract(archive, tmp); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(m.dir, fmt.Sprint(major))
	os.RemoveAll(dest)
	if err := os.Rename(tmp, dest); err != nil {
		return "", err
	}
	if _, err := os.Stat(bin); err != nil {
		return "", fmt.Errorf("java binary missing after extracting Java %d", major)
	}
	log(fmt.Sprintf("Java %d ready.", major))
	return bin, nil
}

func progressLogger(log func(string)) runtimes.Progress {
	return func(done, total int64) {
		if total > 0 {
			log(fmt.Sprintf("  %d%% (%.1f / %.1f MB)", done*100/total, float64(done)/1e6, float64(total)/1e6))
		} else {
			log(fmt.Sprintf("  %.1f MB", float64(done)/1e6))
		}
	}
}

func extract(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	root := filepath.Clean(dest) + string(os.PathSeparator)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := h.Name
		if i := strings.Index(name, "/"); i >= 0 {
			name = name[i+1:]
		} else {
			continue
		}
		if name == "" {
			continue
		}
		target := filepath.Join(dest, name)
		if !strings.HasPrefix(target, root) {
			return fmt.Errorf("unsafe path in archive: %s", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(h.Mode)&0o777)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) {
				continue
			}
			resolved := filepath.Join(filepath.Dir(target), h.Linkname)
			if !strings.HasPrefix(resolved, root) {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			os.Remove(target)
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
		}
	}
}
