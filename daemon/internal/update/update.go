package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"blockhost/daemon/internal/setup"
)

const Repo = "innovateprogram/blockhost"

type Release struct {
	Version    string    `json:"version"`
	Tag        string    `json:"tag"`
	Notes      string    `json:"notes"`
	URL        string    `json:"url"`
	Published  time.Time `json:"published"`
	Prerelease bool      `json:"prerelease"`
	assets     map[string]string
}

type Status struct {
	Current   string        `json:"current"`
	Latest    *Release      `json:"latest,omitempty"`
	Available bool          `json:"available"`
	Beta      bool          `json:"beta"`
	CanApply  bool          `json:"canApply"`
	Checked   *time.Time    `json:"checked,omitempty"`
	Error     string        `json:"error,omitempty"`
	Setup     *setup.Status `json:"setup,omitempty"`
}

type Target struct {
	Asset string
	Path  string
	After func(ctx context.Context, log func(string))
}

type Updater struct {
	mu      sync.Mutex
	current string
	file    string
	beta    bool
	latest  *Release
	checked time.Time
	err     string
	API     string
	Client  *http.Client
	Targets []Target
	CanRun  func() bool
	Restart func()
	Setup   func() setup.Status
	OnNew   func(version string)
}

type saved struct {
	Beta bool `json:"beta"`
}

func New(current, dataDir string) *Updater {
	u := &Updater{
		current: current,
		file:    filepath.Join(dataDir, "update.json"),
		API:     "https://api.github.com/repos/" + Repo + "/releases?per_page=20",
		Client:  &http.Client{Timeout: 10 * time.Minute},
	}
	if b, err := os.ReadFile(u.file); err == nil {
		var s saved
		if json.Unmarshal(b, &s) == nil {
			u.beta = s.Beta
		}
	}
	return u
}

func (u *Updater) Status() Status {
	u.mu.Lock()
	defer u.mu.Unlock()
	st := Status{Current: u.current, Beta: u.beta, Error: u.err, CanApply: u.CanRun != nil && u.CanRun()}
	if u.latest != nil {
		l := *u.latest
		st.Latest = &l
		st.Available = Compare(l.Version, u.current) > 0
	}
	if !u.checked.IsZero() {
		t := u.checked
		st.Checked = &t
	}
	if u.Setup != nil {
		ss := u.Setup()
		st.Setup = &ss
	}
	return st
}

func (u *Updater) SetBeta(on bool) error {
	u.mu.Lock()
	u.beta = on
	u.latest = nil
	u.checked = time.Time{}
	u.mu.Unlock()
	b, _ := json.Marshal(saved{Beta: on})
	if err := os.MkdirAll(filepath.Dir(u.file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(u.file, b, 0o644)
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

func (u *Updater) Check(ctx context.Context) Status {
	u.mu.Lock()
	beta := u.beta
	u.mu.Unlock()
	rel, err := u.fetch(ctx, beta)
	u.mu.Lock()
	u.checked = time.Now()
	if err != nil {
		u.err = "Could not check for updates: " + err.Error()
	} else {
		u.err = ""
		u.latest = rel
	}
	u.mu.Unlock()
	return u.Status()
}

func (u *Updater) fetch(ctx context.Context, beta bool) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.API, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "BlockHost/"+u.current)
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return nil, errors.New("GitHub is limiting requests, try again in an hour")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered HTTP %d", resp.StatusCode)
	}
	var list []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return nil, err
	}
	var best *Release
	for _, r := range list {
		if r.Draft || (r.Prerelease && !beta) {
			continue
		}
		v := strings.TrimPrefix(r.TagName, "v")
		if !valid(v) {
			continue
		}
		if best != nil && Compare(v, best.Version) <= 0 {
			continue
		}
		rel := &Release{Version: v, Tag: r.TagName, Notes: r.Body, URL: r.HTMLURL, Published: r.PublishedAt, Prerelease: r.Prerelease, assets: map[string]string{}}
		for _, a := range r.Assets {
			rel.assets[a.Name] = a.URL
		}
		best = rel
	}
	if best == nil {
		return nil, errors.New("no releases found")
	}
	if len(best.Notes) > 4000 {
		best.Notes = best.Notes[:4000]
	}
	return best, nil
}

func (u *Updater) Run(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if st := u.Check(ctx); st.Available && st.Latest != nil && u.OnNew != nil {
			u.OnNew(st.Latest.Version)
		}
		t.Reset(6 * time.Hour)
	}
}

func (u *Updater) Apply(ctx context.Context, log func(string)) error {
	if u.CanRun == nil || !u.CanRun() {
		return errors.New("updating BlockHost needs BlockHost OS")
	}
	st := u.Check(ctx)
	if st.Error != "" {
		return errors.New(st.Error)
	}
	if !st.Available {
		log("BlockHost " + st.Current + " is already the newest version.")
		return nil
	}
	u.mu.Lock()
	rel := u.latest
	u.mu.Unlock()
	log(fmt.Sprintf("Updating BlockHost %s to %s", st.Current, rel.Version))
	sumURL, ok := rel.assets["SHA256SUMS"]
	if !ok {
		return errors.New("the release has no SHA256SUMS file")
	}
	sums, err := u.sums(ctx, sumURL)
	if err != nil {
		return fmt.Errorf("could not read SHA256SUMS: %w", err)
	}
	type staged struct {
		tmp string
		t   Target
	}
	var done []staged
	cleanup := func() {
		for _, s := range done {
			os.Remove(s.tmp)
		}
	}
	for _, t := range u.Targets {
		if _, err := os.Stat(t.Path); err != nil {
			continue
		}
		url, ok := rel.assets[t.Asset]
		if !ok {
			cleanup()
			return fmt.Errorf("the release has no %s file", t.Asset)
		}
		want, ok := sums[t.Asset]
		if !ok {
			cleanup()
			return fmt.Errorf("SHA256SUMS has no entry for %s", t.Asset)
		}
		log("Downloading " + t.Asset)
		tmp := t.Path + ".new"
		if err := u.download(ctx, url, tmp, want); err != nil {
			os.Remove(tmp)
			cleanup()
			return fmt.Errorf("%s: %w", t.Asset, err)
		}
		log("Checksum OK: " + t.Asset)
		done = append(done, staged{tmp, t})
	}
	for _, s := range done {
		if err := os.Rename(s.tmp, s.t.Path); err != nil {
			cleanup()
			return err
		}
		log("Installed " + s.t.Path)
	}
	for _, s := range done {
		if s.t.After != nil {
			s.t.After(ctx, log)
		}
	}
	log("BlockHost " + rel.Version + " is installed. The BlockHost service restarts in a few seconds; Minecraft servers keep running.")
	if u.Restart != nil {
		go func() {
			time.Sleep(3 * time.Second)
			u.Restart()
		}()
	}
	return nil
}

func (u *Updater) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "BlockHost/"+u.current)
	resp, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download failed with HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (u *Updater) sums(ctx context.Context, url string) (map[string]string, error) {
	resp, err := u.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && len(f[0]) == 64 {
			out[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return out, sc.Err()
}

func (u *Updater) download(ctx context.Context, url, dest, want string) error {
	resp, err := u.get(ctx, url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 512<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return errors.New("checksum does not match, the download is damaged")
	}
	return os.Chmod(dest, 0o755)
}

func valid(v string) bool {
	core, _, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.Atoi(p); err != nil {
			return false
		}
	}
	return true
}

func Compare(a, b string) int {
	ac, ap, _ := strings.Cut(strings.TrimPrefix(a, "v"), "-")
	bc, bp, _ := strings.Cut(strings.TrimPrefix(b, "v"), "-")
	as, bs := strings.Split(ac, "."), strings.Split(bc, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case ap == bp:
		return 0
	case ap == "":
		return 1
	case bp == "":
		return -1
	}
	af, bf := strings.Split(ap, "."), strings.Split(bp, ".")
	for i := 0; i < len(af) && i < len(bf); i++ {
		x, xe := strconv.Atoi(af[i])
		y, ye := strconv.Atoi(bf[i])
		switch {
		case xe == nil && ye == nil && x != y:
			if x < y {
				return -1
			}
			return 1
		case xe == nil && ye != nil:
			return -1
		case xe != nil && ye == nil:
			return 1
		case xe != nil && ye != nil && af[i] != bf[i]:
			if af[i] < bf[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(af) < len(bf):
		return -1
	case len(af) > len(bf):
		return 1
	}
	return 0
}
