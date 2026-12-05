package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"blockhost/daemon/internal/api"
	"blockhost/daemon/internal/java"
	"blockhost/daemon/internal/runtimes"
	"blockhost/daemon/internal/servers"
	"blockhost/daemon/internal/stats"
	"blockhost/daemon/internal/store"
	"blockhost/daemon/web"
)

var version = "0.1.0-dev"

func defaultDataDir() string {
	if os.Geteuid() == 0 {
		return "/srv/blockhost"
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share", "blockhost")
	}
	return "blockhost-data"
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "address to serve the panel on")
	dataDir := flag.String("data", defaultDataDir(), "data directory")
	webDir := flag.String("web", "", "serve the web UI from this directory instead of the embedded copy")
	dev := flag.Bool("dev", false, "development mode (allow cross-origin WebSocket connections)")
	flag.Parse()

	dir, err := filepath.Abs(*dataDir)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}

	st, err := store.Open(filepath.Join(dir, "blockhost.db"))
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer st.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	bg, stopBg := context.WithCancel(context.Background())
	defer stopBg()

	mgr, err := servers.NewManager(bg, dir, st, java.NewManager(filepath.Join(dir, "java")), runtimes.All(), stats.TotalMemory())
	if err != nil {
		log.Fatalf("load servers: %v", err)
	}
	sampler := stats.NewSampler(dir, st, mgr.Samples)
	go sampler.Run(bg)
	go mgr.Run(bg)

	webFS := web.Dist()
	if *webDir != "" {
		webFS = os.DirFS(*webDir)
	}
	a := &api.API{Version: version, Servers: mgr, Stats: sampler, Store: st, Web: webFS, Dev: *dev}
	srv := &http.Server{Addr: *listen, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second}

	go func() {
		log.Printf("BlockHost %s listening on http://%s (data: %s)", version, *listen, dir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down, stopping Minecraft servers...")
	shutdownCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	srv.Shutdown(shutdownCtx)
	done()
	mgr.Shutdown(60 * time.Second)
	stopBg()
}
