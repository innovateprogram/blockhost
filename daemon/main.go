package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"blockhost/daemon/internal/api"
	"blockhost/daemon/internal/auth"
	"blockhost/daemon/internal/ddns"
	"blockhost/daemon/internal/java"
	"blockhost/daemon/internal/jobs"
	"blockhost/daemon/internal/mcrun"
	"blockhost/daemon/internal/notify"
	"blockhost/daemon/internal/offsite"
	"blockhost/daemon/internal/runtimes"
	"blockhost/daemon/internal/servers"
	"blockhost/daemon/internal/setup"
	"blockhost/daemon/internal/stats"
	"blockhost/daemon/internal/store"
	"blockhost/daemon/internal/system"
	"blockhost/daemon/internal/tasks"
	"blockhost/daemon/internal/tlscert"
	"blockhost/daemon/internal/update"
	"blockhost/daemon/internal/upnp"
	"blockhost/daemon/internal/wifisetup"
	"blockhost/daemon/web"
)

var version = "0.5.2"

func defaultDataDir() string {
	if os.Geteuid() == 0 {
		return "/srv/blockhost"
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share", "blockhost")
	}
	return "blockhost-data"
}

func defaultTLSListen() string {
	if os.Geteuid() == 0 {
		return ":443"
	}
	return ""
}

type quietTLS struct{}

func (quietTLS) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("TLS handshake error")) {
		return len(p), nil
	}
	return os.Stderr.Write(p)
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "mc-run" {
		os.Exit(mcrun.Main(os.Args[2]))
	}
	if len(os.Args) >= 2 && os.Args[1] == "wifi-setup" {
		os.Exit(wifisetup.Main(os.Args[2:]))
	}
	listen := flag.String("listen", "127.0.0.1:8080", "address to serve the panel on over HTTP")
	tlsListen := flag.String("tls-listen", defaultTLSListen(), "address to serve HTTPS on with the self-signed certificate, e.g. 127.0.0.1:8443 (empty disables it; default :443 as root, off otherwise)")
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

	au, err := auth.New(st)
	if err != nil {
		log.Fatalf("auth: %v", err)
	}
	if !au.SetupDone() {
		code := au.SetupCode()
		os.WriteFile(filepath.Join(dir, "setup-code"), []byte(code+"\n"), 0o600)
		log.Printf("first-boot setup is not finished; setup code: %s (only needed when setting up from another machine)", code)
	} else {
		os.Remove(filepath.Join(dir, "setup-code"))
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	bg, stopBg := context.WithCancel(context.Background())
	defer stopBg()

	activity := stats.NewActivity()
	jb := jobs.New()
	mgr, err := servers.NewManager(bg, dir, st, java.NewManager(filepath.Join(dir, "java")), runtimes.All(), stats.TotalMemory(), jb, activity.Active)
	if err != nil {
		log.Fatalf("load servers: %v", err)
	}
	sampler := stats.NewSampler(dir, st, mgr.Samples)
	go sampler.Run(bg, activity.Active)
	go mgr.Run(bg)
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-bg.Done():
				return
			case <-t.C:
				au.Prune()
			}
		}
	}()

	webFS := web.Dist()
	if *webDir != "" {
		webFS = os.DirFS(*webDir)
	}

	var cert tls.Certificate
	fingerprint := ""
	if *tlsListen != "" {
		cert, fingerprint, err = tlscert.Ensure(filepath.Join(dir, "tls"), system.Hostname())
		if err != nil {
			log.Fatalf("tls certificate: %v", err)
		}
	}

	tm, err := tasks.New(dir, mgr)
	if err != nil {
		log.Fatalf("load tasks: %v", err)
	}
	go tm.Run(bg)

	off := offsite.New(dir)
	mgr.AfterBackup = off.Copy

	nt := notify.New(dir)
	if fp := strings.ToLower(strings.ReplaceAll(fingerprint, ":", "")); len(fp) >= 16 {
		nt.Host = fp[:16]
	}
	mgr.OnEvent = serverAlerts(nt)
	go nt.Run(bg)
	go nt.Watch(bg, time.Minute, func() (notify.Usage, bool) {
		m, d, ok := stats.Usage(dir)
		return notify.Usage{Mem: m, Disk: d}, ok
	})

	dd := ddns.New(dir)
	dd.PublicIP = upnp.PublicIP
	mgr.PublicName = dd.Address
	go dd.Run(bg)

	up := update.New(version, dir)
	up.CanRun = func() bool {
		return system.IsRoot() && system.HasSystemd() && strings.HasPrefix(os.Args[0], "/usr/bin/")
	}
	up.Targets = []update.Target{
		{Asset: "blockhostd-linux-amd64", Path: "/usr/bin/blockhostd"},
		{Asset: "blockhost-ui-linux-amd64", Path: "/usr/bin/blockhost-ui", After: system.RestartUIIfRunning},
	}
	up.Restart = system.RestartDaemon
	up.OnNew = nt.NewVersion
	go up.Run(bg)
	if up.CanRun() {
		sr := setup.New(dir, setup.Steps)
		up.Setup = sr.Status
		go sr.Run(bg)
	}

	a := &api.API{
		DDNS:        dd,
		Offsite:     off,
		Notify:      nt,
		Tasks:       tm,
		Updater:     up,
		Version:     version,
		DataDir:     dir,
		Servers:     mgr,
		Stats:       sampler,
		Activity:    activity,
		Store:       st,
		Auth:        au,
		Jobs:        jb,
		Web:         webFS,
		Dev:         *dev,
		Fingerprint: fingerprint,
	}
	issueCode := ""
	if !au.SetupDone() {
		issueCode = au.SetupCode()
	}
	system.WriteIssue(issueCode, a.BrowserEnabled())
	go system.WatchConsoleWifi(bg)
	handler := a.Handler()
	srv := &http.Server{Addr: *listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	var tlsSrv *http.Server
	if *tlsListen != "" {
		tlsSrv = &http.Server{
			Addr:              *tlsListen,
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
			TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
			ErrorLog:          log.New(quietTLS{}, "", log.LstdFlags),
		}
		go func() {
			log.Printf("HTTPS on https://%s (certificate SHA-256 %s)", *tlsListen, fingerprint)
			if err := tlsSrv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("https: %v", err)
			}
		}()
	}

	go func() {
		log.Printf("BlockHost %s listening on http://%s (data: %s)", version, *listen, dir)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	fmt.Fprintln(os.Stderr)
	if mgr.Mode() == "systemd" {
		log.Printf("shutting down; Minecraft servers keep running in their own units")
	} else {
		log.Printf("shutting down, stopping Minecraft servers...")
	}
	shutdownCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	srv.Shutdown(shutdownCtx)
	if tlsSrv != nil {
		tlsSrv.Shutdown(shutdownCtx)
	}
	done()
	mgr.Shutdown(60 * time.Second)
	stopBg()
}
