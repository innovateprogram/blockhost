package servers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/runtimes"
)

type modrinthVersion struct {
	VersionNumber string `json:"version_number"`
	Files         []struct {
		URL      string `json:"url"`
		Filename string `json:"filename"`
		Primary  bool   `json:"primary"`
		Hashes   struct {
			SHA1 string `json:"sha1"`
		} `json:"hashes"`
	} `json:"files"`
}

func chunkyInstalled(dir string) bool {
	matches, _ := filepath.Glob(filepath.Join(dir, "plugins", "Chunky*.jar"))
	return len(matches) > 0
}

func installChunky(ctx context.Context, dir, mcVersion string, log func(string)) error {
	base := "https://api.modrinth.com/v2/project/chunky/version?loaders=" + url.QueryEscape(`["paper"]`)
	var versions []modrinthVersion
	if err := runtimes.GetJSON(ctx, base+"&game_versions="+url.QueryEscape(`["`+mcVersion+`"]`), &versions); err != nil {
		return err
	}
	if len(versions) == 0 {
		log("No Chunky build is tagged for " + mcVersion + ", using the latest Paper build.")
		if err := runtimes.GetJSON(ctx, base, &versions); err != nil {
			return err
		}
	}
	if len(versions) == 0 || len(versions[0].Files) == 0 {
		return errors.New("Chunky is not available on Modrinth")
	}
	v := versions[0]
	f := v.Files[0]
	for _, c := range v.Files {
		if c.Primary {
			f = c
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "plugins"), 0o755); err != nil {
		return err
	}
	log("Downloading Chunky " + v.VersionNumber + "...")
	name := filepath.Base(f.Filename)
	if !strings.HasPrefix(name, "Chunky") || !strings.HasSuffix(name, ".jar") {
		name = "Chunky-" + v.VersionNumber + ".jar"
	}
	return runtimes.Download(ctx, f.URL, filepath.Join(dir, "plugins", name), &runtimes.Artifact{SHA1: f.Hashes.SHA1}, nil)
}

var PregenRadii = []int{500, 1000, 2000, 3000, 5000}

func (m *Manager) StartPregen(id string, radius int) (*jobs.Job, error) {
	in, err := m.get(id)
	if err != nil {
		return nil, err
	}
	cfg := in.Config()
	if cfg.Type != "paper" {
		return nil, badRequest("world pre-generation needs a Paper server")
	}
	if !cfg.Installed {
		return nil, conflict("server is not installed")
	}
	valid := false
	for _, r := range PregenRadii {
		valid = valid || r == radius
	}
	if !valid {
		return nil, badRequest("unsupported radius")
	}
	if err := in.beginTask("pre-generation"); err != nil {
		return nil, err
	}
	return m.jobs.Start("pregen", id, fmt.Sprintf("Pre-generate %d blocks", radius), func(j *jobs.Job) error {
		defer in.endTask()
		return m.runPregen(in, radius, j.Log)
	}), nil
}

func (m *Manager) runPregen(in *Instance, radius int, log func(string)) error {
	ctx, cancel := context.WithTimeout(m.ctx, 10*time.Minute)
	defer cancel()
	cfg := in.Config()
	fresh := false
	if !chunkyInstalled(in.dir) {
		if err := installChunky(ctx, in.dir, cfg.Version, log); err != nil {
			return err
		}
		in.logf("Chunky installed.")
		fresh = true
	}
	in.mu.Lock()
	state := in.state
	in.mu.Unlock()
	switch {
	case state == StateRunning && fresh:
		log("Restarting the server to load Chunky...")
		if err := m.Restart(cfg.ID); err != nil {
			return err
		}
		time.Sleep(time.Second)
	case state == StateStopped || state == StateCrashed:
		log("Starting the server...")
		if err := m.Start(cfg.ID); err != nil {
			return err
		}
	case state == StateRunning, state == StateStarting:
	default:
		return conflict("server is %s", state)
	}
	log("Waiting for the server to finish starting...")
	if err := in.waitFor(StateRunning, 10*time.Minute); err != nil {
		return err
	}
	world := in.property("level-name", "world")
	for _, c := range []string{"chunky world " + world, "chunky center 0 0", fmt.Sprintf("chunky radius %d", radius), "chunky quiet 10", "chunky start", "chunky confirm"} {
		if err := in.command(c); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
	}
	log(fmt.Sprintf("Chunky is generating a %d block radius around 0,0. Progress shows in the console.", radius))
	return nil
}

func (m *Manager) CancelPregen(id string) error {
	in, err := m.get(id)
	if err != nil {
		return err
	}
	if !chunkyInstalled(in.dir) {
		return conflict("Chunky is not installed")
	}
	return in.command("chunky cancel")
}

func (in *Instance) waitFor(want State, timeout time.Duration) error {
	ch, cancel := in.console.Watch()
	defer cancel()
	in.mu.Lock()
	st := in.state
	in.mu.Unlock()
	if st == want {
		return nil
	}
	t := time.After(timeout)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return errors.New("server went away")
			}
			if e.Type != "state" {
				continue
			}
			switch State(e.Data) {
			case want:
				return nil
			case StateCrashed, StateDeleted, StateInstallFailed:
				return fmt.Errorf("server is %s", e.Data)
			case StateStopped:
				in.mu.Lock()
				cur, pending := in.state, in.restartPending
				in.mu.Unlock()
				if !pending && cur != StateStarting && cur != StateRunning {
					return errors.New("server was stopped")
				}
			}
		case <-t:
			return errors.New("timed out waiting for the server")
		}
	}
}
