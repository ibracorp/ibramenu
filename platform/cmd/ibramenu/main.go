// Command ibramenu runs the IBRAMENU 3.0 server.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	// The time zones, for computers and containers that have none of their
	// own. Schedules run at a time of day in the person's zone.
	_ "time/tzdata"

	"github.com/ibracorp/ibramenu/platform/internal/alerts"
	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/backup"
	"github.com/ibracorp/ibramenu/platform/internal/config"
	"github.com/ibracorp/ibramenu/platform/internal/demo"
	"github.com/ibracorp/ibramenu/platform/internal/demosite"
	"github.com/ibracorp/ibramenu/platform/internal/diagnostics"
	"github.com/ibracorp/ibramenu/platform/internal/guard"
	"github.com/ibracorp/ibramenu/platform/internal/hosts"
	"github.com/ibracorp/ibramenu/platform/internal/overview"
	"github.com/ibracorp/ibramenu/platform/internal/pbs"
	"github.com/ibracorp/ibramenu/platform/internal/provision"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/schedule"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/server"
	"github.com/ibracorp/ibramenu/platform/internal/store"
	"github.com/ibracorp/ibramenu/platform/internal/updates"
	"github.com/ibracorp/ibramenu/platform/internal/usage"
	"github.com/ibracorp/ibramenu/platform/internal/webtls"
	"github.com/ibracorp/ibramenu/platform/web"
)

// version is set when a release is built.
var version = "3.0.0-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:])
	if errors.Is(err, errRestart) {
		// A backup was restored. Starting again as the same process works
		// the same in a container, under systemd and in a terminal.
		program, err := os.Executable()
		if err == nil {
			err = syscall.Exec(program, os.Args, os.Environ())
		}
		// Whatever keeps IBRAMENU running starts it again after this.
		slog.Error("IBRAMENU couldn't start itself again after the restore: start it again, and it carries on", "error", err)
		os.Exit(1)
	}
	if err != nil {
		slog.Error("IBRAMENU stopped", "error", err)
		os.Exit(1)
	}
}

// errRestart ends run when IBRAMENU has to start again with restored data.
var errRestart = errors.New("restart")

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println(version)
		return nil
	}
	if len(args) == 1 && (args[0] == "licences" || args[0] == "licenses") {
		return printLicences(os.Stdout)
	}
	// "reset-password NAME" resets the account of that name.
	var resetName string
	if len(args) == 2 && args[0] == "reset-password" {
		resetName, args = args[1], args[:1]
	}
	if len(args) > 1 || len(args) == 1 && args[0] != "reset-password" && args[0] != "healthcheck" && args[0] != "certificate" && args[0] != "demo" && args[0] != "public-demo" {
		return errors.New("usage: ibramenu [demo | public-demo | reset-password [NAME] | certificate | healthcheck | version | licences]")
	}
	// A demo has made-up servers and keeps nothing: see the package demo.
	demoMode := len(args) == 1 && args[0] == "demo"

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	// Also ends when a restore asks for a restart.
	ctx, stopAll := context.WithCancel(ctx)
	defer stopAll()

	if len(args) == 1 && args[0] == "healthcheck" {
		return healthcheck(ctx, cfg.Listen)
	}
	// A demo for strangers: every visitor gets a demo of their own.
	if len(args) == 1 && args[0] == "public-demo" {
		return publicDemo(ctx, cfg)
	}

	// A backup that was restored from the web interface moves into place
	// here, before anything is opened. Only the server itself does this, not
	// a command that runs beside it.
	paths := backup.Paths{DataDir: cfg.DataDir, KeyFile: cfg.KeyFile}
	restored := false
	if len(args) == 0 && !demoMode {
		if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
			return err
		}
		if restored, err = backup.ApplyPending(paths); err != nil {
			return fmt.Errorf("finish restoring the backup: %w", err)
		}
		if restored {
			slog.Info("the backup is restored. What was here before is kept in the folder before-restore of the data folder",
				"folder", filepath.Join(cfg.DataDir, "before-restore"))
		}
	}

	if demoMode {
		// From here on, nothing touches the data folder of an installation.
		cleanup, err := demo.Prepare(&cfg)
		if err != nil {
			return err
		}
		defer cleanup()
	}

	// The certificate of the web interface. It is made on the first start.
	var certificates *webtls.Certificates
	if cfg.HTTPS {
		names, err := webtls.ParseNames(cfg.HTTPSNames)
		if err != nil {
			return fmt.Errorf("IBRAMENU_HTTPS_NAMES: %w", err)
		}
		certificates, err = webtls.Open(webtls.Options{Dir: filepath.Join(cfg.DataDir, "https"),
			CertFile: cfg.HTTPSCert, KeyFile: cfg.HTTPSKey, Names: names})
		if err != nil {
			return fmt.Errorf("prepare HTTPS (IBRAMENU_HTTPS=off turns it off): %w", err)
		}
	}
	if len(args) == 1 && args[0] == "certificate" {
		return describeCertificate(certificates)
	}

	db, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer db.Close()
	if restored {
		// Everyone signs in again. A session that was open when the backup
		// was made may have been ended since, and must not come back.
		if _, err := db.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
			return fmt.Errorf("end the sessions of the restored backup: %w", err)
		}
	}
	if len(args) == 0 {
		// Before anything picks work up: what was under way when a backup
		// was made, or before IBRAMENU was off for a long time, ends here.
		ended, err := store.AtStart(ctx, db, time.Now(), restored, backup.RestoredBy(paths))
		if err != nil {
			return fmt.Errorf("end what was under way before this start: %w", err)
		}
		if len(ended.Ended) > 0 {
			slog.Warn("IBRAMENU did not go on with what was under way before this start. The audit log and Home say what was ended",
				"after a restore", ended.Restored, "ended", len(ended.Ended))
		}
	}
	if restored {
		if err := backup.Finish(paths); err != nil {
			return err
		}
	}

	if len(args) == 1 && args[0] == "reset-password" {
		name, password, twoFactorOff, err := auth.ResetPassword(ctx, db, resetName)
		if err != nil {
			return err
		}
		fmt.Printf("Name:         %s\nNew password: %s\n", name, password)
		if twoFactorOff {
			fmt.Println("Two-factor codes are now off, and the old recovery codes no longer work.\nTurn them back on from the Account page.")
		}
		return nil
	}

	box, err := secrets.Load(cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("open the key file: %w", err)
	}

	authService, err := auth.New(ctx, db, box)
	if err != nil {
		return err
	}
	authService.SignOutAfter(cfg.SignOutAfter)

	proxmoxService := proxmox.NewService(db, box)
	if err := proxmoxService.Resume(ctx); err != nil {
		return fmt.Errorf("pick up the jobs: %w", err)
	}
	go guard.Keep(ctx, "following the jobs in Proxmox", proxmoxService.Watch)

	// Creates new guests step by step, and picks up where it was.
	createService := provision.NewService(db, proxmoxService)
	createService.Protect(box)
	if err := createService.Resume(ctx); err != nil {
		return fmt.Errorf("pick up the create runs: %w", err)
	}

	agentDir := cfg.AgentDir
	if agentDir == "" {
		program, err := os.Executable()
		if err != nil {
			return err
		}
		agentDir = filepath.Join(filepath.Dir(program), "agents")
	}
	hostService, err := hosts.NewService(ctx, db, box, agentDir)
	if err != nil {
		return fmt.Errorf("prepare the agent port: %w", err)
	}

	// Gives up the changes that an agent never fetched or never answered.
	go guard.Keep(ctx, "following the changes on Linux servers", hostService.Watch)

	// Starts the scheduled checks when their time comes, and picks up the
	// ones that a restart interrupted.
	schedules := schedule.New(db, hostService, proxmoxService)

	// Tells people on their phone, in a chat or by email when something needs attention:
	// a scheduled run that found a problem, a server that stopped
	// responding, a backup that failed.
	alertService := alerts.New(db, box)
	schedules.OnEnd(func(ctx context.Context, run schedule.Run) {
		if event, worth := alerts.FromRun(run); worth {
			alertService.Raise(ctx, event)
		}
		alertService.Forget(ctx, alerts.SlowRunKey(run))
	})
	// A run that hangs holds its schedule, and every later run is skipped
	// without a word. So it is worth an alert of its own, once.
	schedules.OnSlow(func(ctx context.Context, run schedule.Run) {
		alertService.RaiseOnce(ctx, alerts.SlowRunKey(run), alerts.FromSlowRun(run, time.Now()))
	})
	// Right after a start the servers need a moment to find IBRAMENU again.
	schedules.WaitWhile(hostService.Reconnecting)
	go guard.Keep(ctx, "running the schedules", schedules.Watch)
	alertService.Summarise(overview.New(hostService, proxmoxService, schedules))
	if certificates != nil {
		alertService.WatchCertificate(func() (time.Time, bool) {
			info := certificates.Info()
			return info.NotAfter, info.Own
		})
	}
	go guard.Keep(ctx, "watching for alerts", func(ctx context.Context) { alertService.Watch(ctx, hostService, proxmoxService) })

	usageService := usage.New(db)

	// Clears the finished jobs, runs and audit log lines that are older
	// than the settings keep. A demo is gone before any of it is old.
	if !demoMode {
		go guard.Keep(ctx, "clearing old history", func(ctx context.Context) {
			store.KeepTrimmed(ctx, db, store.Keep{History: cfg.KeepHistory, Audit: cfg.KeepAudit})
		})
	}

	// Notes once a minute that IBRAMENU is running, so that the next start
	// knows how long it was off.
	if len(args) == 0 {
		go guard.Keep(ctx, "noting that IBRAMENU is running", func(ctx context.Context) { store.KeepAlive(ctx, db) })
	}

	failed := make(chan error, 2)
	// The port for the agents of Linux servers. It encrypts by itself, and
	// each side recognises the other by its key.
	var agentSrv *http.Server
	agentPort, agentAddress := "", ""
	if cfg.AgentListen != "" {
		tlsConfig, err := hostService.TLSConfig()
		if err != nil {
			return err
		}
		agentListener, err := tls.Listen("tcp", cfg.AgentListen, tlsConfig)
		if err != nil {
			return fmt.Errorf("open the agent port (IBRAMENU_AGENT_LISTEN=off turns it off): %w", err)
		}
		agentAddress = agentListener.Addr().String()
		_, agentPort, _ = net.SplitHostPort(agentAddress)
		agentSrv = &http.Server{
			Handler:           hostService.AgentHandler(),
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      time.Minute, // longer than an agent's call is kept open
			IdleTimeout:       2 * time.Minute,
			// Ends the calls that are kept open when IBRAMENU stops.
			BaseContext: func(net.Listener) context.Context { return ctx },
			// Port scans and strangers are not worth a line each.
			ErrorLog: slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
		}
		go func() { failed <- agentSrv.Serve(agentListener) }()
		slog.Info("the agent port is open", "address", agentListener.Addr().String())
	}

	// A run can set up the server it created only while agents can call.
	// A demo never does: setting up signs in to another machine over SSH.
	if agentPort != "" && !demoMode {
		createService.EnableSetup(box, hostService, agentPort)
	}
	go guard.Keep(ctx, "creating guests", createService.Watch)

	// The reverse proxies in front of the web interface, if any. Only what
	// they say about where a request came from is believed.
	proxies, err := server.ParseProxies(os.Getenv("IBRAMENU_TRUSTED_PROXIES"))
	if err != nil {
		return fmt.Errorf("IBRAMENU_TRUSTED_PROXIES: %w", err)
	}

	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	// A demo has nothing worth a backup, and must never take in the data of
	// a real installation, so it gets no backups at all.
	restart := make(chan struct{}, 1)
	var options []server.Option
	if !demoMode {
		options = append(options, server.WithBackup(paths, func() {
			select {
			case restart <- struct{}{}:
			default: // already asked
			}
		}))
	}
	// Backs IBRAMENU itself up to a folder on the days the administrator
	// chose, and tells them when that fails.
	if !demoMode {
		scheduled := backup.NewScheduler(db, box, paths, cfg.BackupDir, version)
		scheduled.OnFailure(func(ctx context.Context, failure backup.Failure) {
			alertService.Raise(ctx, alerts.Event{Kind: alerts.Backup, About: alerts.OwnBackup, Level: alerts.Problem, Title: "IBRAMENU couldn't back itself up",
				Lines: failure.Lines()})
		})
		scheduled.OnRecovered(func(ctx context.Context) {
			alertService.Raise(ctx, alerts.Event{Kind: alerts.Backup, About: alerts.OwnBackup, Level: alerts.Recovered, Title: "IBRAMENU backed itself up after all",
				Lines: []string{"Trying again worked. The new backup was read back and checked."}})
		})
		options = append(options, server.WithScheduledBackups(scheduled))
		go guard.Keep(ctx, "backing up IBRAMENU on its schedule", scheduled.Watch)
	}
	// Looks once a day whether a newer IBRAMENU has been released, and
	// only tells the administrators. A demo never asks anyone anything.
	if cfg.UpdateCheck && !demoMode {
		checker := updates.New(version)
		options = append(options, server.WithUpdates(checker))
		alertService.WatchVersion(func() (alerts.Release, bool) {
			newer, found := checker.Newer()
			return alerts.Release{Version: newer.Version, URL: newer.URL}, found
		})
		go guard.Keep(ctx, "looking for a newer IBRAMENU", checker.Run)
	}
	// What the diagnostics file says about the settings: switches, never values.
	about := diagnostics.Setup{HTTPS: "off", HTTPSAlways: cfg.HTTPSAlways, TrustedProxies: len(proxies) > 0,
		UpdateCheck: cfg.UpdateCheck, KeepHistoryDays: int(cfg.KeepHistory.Hours() / 24), KeepAuditDays: int(cfg.KeepAudit.Hours() / 24),
		Demo: demoMode, Started: time.Now()}
	if cfg.HTTPS && cfg.HTTPSCert != "" {
		about.HTTPS = "own-certificate"
	} else if cfg.HTTPS {
		about.HTTPS = "made-by-ibramenu"
	}
	if host, _, err := net.SplitHostPort(cfg.Listen); err == nil {
		address, err := netip.ParseAddr(host)
		about.Open = host != "localhost" && (err != nil || !address.IsLoopback())
	}
	options = append(options, server.WithDiagnostics(about))
	handler := server.New(version, db, authService, proxmoxService, hostService, createService, schedules, alertService, agentPort, web.Files(), options...)
	if demoMode {
		slog.Info("preparing the demo: made-up servers, and nothing is kept")
		running, err := demo.Start(ctx, demo.Parts{Version: version, Auth: authService, Proxmox: proxmoxService,
			Backups: pbs.NewService(db, box), Hosts: hostService,
			Schedules: schedules, Usage: usageService, DataDir: cfg.DataDir, AgentAddress: agentAddress})
		if err != nil {
			listener.Close()
			return fmt.Errorf("start the demo: %w", err)
		}
		// A demo that a public demo started tells its visitor when it ends.
		running.Public = os.Getenv(demosite.PlaceEnv) != ""
		handler = running.Guard(handler)
	}
	// Writes down every five minutes how busy the servers are, for the
	// graphs, and keeps a week of it. A demo has filled in its week by now.
	go guard.Keep(ctx, "recording usage for the graphs", func(ctx context.Context) { usageService.Run(ctx, hostService, proxmoxService) })
	handler = server.BehindProxies(handler, proxies)
	scheme := "http"
	if certificates != nil {
		// The same port answers HTTPS and plain HTTP, so the address that
		// people and reverse proxies already use keeps working. A browser
		// that comes over plain HTTP is sent on to HTTPS.
		scheme = "https"
		listener = webtls.Listen(listener, certificates.Config())
		handler = server.RequireHTTPS(handler, proxies, certificates.Info().Own, cfg.HTTPSAlways)
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	go func() { failed <- srv.Serve(listener) }()
	slog.Info("IBRAMENU is running", "version", version, "address", scheme+"://"+listener.Addr().String())
	if certificates != nil {
		info := certificates.Info()
		if info.Own {
			slog.Info("HTTPS uses your own certificate", "valid until", info.NotAfter.Format(time.DateOnly), "fingerprint (SHA-256)", info.Fingerprint)
			if cfg.HTTPSAlways {
				slog.Info("browsers are told to always use HTTPS for this name, on every port, for the next 30 days (IBRAMENU_HTTPS_ALWAYS)")
			}
		} else {
			slog.Info("HTTPS uses a certificate that IBRAMENU made, so a browser warns the first time: check that it shows this fingerprint",
				"fingerprint (SHA-256)", info.Fingerprint)
		}
	}
	if len(proxies) > 0 {
		slog.Info("requests through these reverse proxies count for the address the proxy names", "proxies", fmt.Sprint(proxies))
	}
	if demoMode {
		slog.Info("this is a demo: sign in with the name and password below. Everything is made up and is gone when it stops",
			"name", demo.Name, "password", demo.Password)
	}
	if code := authService.SetupCode(); code != "" {
		slog.Info("open the address to set up IBRAMENU", "setup code", code)
	}
	if address, ok := listener.Addr().(*net.TCPAddr); ok && !address.IP.IsLoopback() && certificates == nil {
		slog.Warn("HTTPS is turned off and other computers can connect, so passwords are not encrypted on the way unless a reverse proxy with HTTPS is in front")
	}

	var result error
	select {
	case err := <-failed:
		return err
	case <-restart:
		result = errRestart
		stopAll() // ends the calls that agents keep open
	case <-ctx.Done():
	}

	// Let requests that are under way finish before the database closes.
	slog.Info("IBRAMENU is stopping")
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if agentSrv != nil {
		if err := agentSrv.Shutdown(stopCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	if err := srv.Shutdown(stopCtx); err != nil && !errors.Is(err, http.ErrServerClosed) && result == nil {
		return err
	}
	return result
}

// publicDemo runs the site that gives every visitor a demo of their own.
// It keeps nothing, and opens no data folder.
func publicDemo(ctx context.Context, cfg config.Config) error {
	number := func(name string, standard, least, most int) (int, error) {
		v := os.Getenv(name)
		if v == "" {
			return standard, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < least || n > most {
			return 0, fmt.Errorf("%s must be a number from %d to %d, not %q", name, least, most, v)
		}
		return n, nil
	}
	places, err := number("IBRAMENU_DEMO_PLACES", 10, 1, 200)
	if err != nil {
		return err
	}
	minutes, err := number("IBRAMENU_DEMO_MINUTES", 30, 5, 240)
	if err != nil {
		return err
	}
	proxies, err := server.ParseProxies(os.Getenv("IBRAMENU_TRUSTED_PROXIES"))
	if err != nil {
		return fmt.Errorf("IBRAMENU_TRUSTED_PROXIES: %w", err)
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	site, err := demosite.New(demosite.Options{
		Command: []string{program, "demo"}, Places: places, PerAddress: 2,
		Lifetime: time.Duration(minutes) * time.Minute, Idle: 10 * time.Minute,
		InstallURL:   "https://github.com/ibracorp/ibramenu#readme",
		CommunityURL: "https://discord.gg/VWAG7rZ",
	})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           server.BehindProxies(site, proxies),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // starting a demo answers once it runs
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug),
	}
	done := make(chan struct{})
	go func() {
		site.Run(ctx)
		close(done)
	}()
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	slog.Info("the public demo is running: put HTTPS in front of it, and see the guide before it goes on the internet",
		"address", "http://"+listener.Addr().String(), "demos at once", places, "minutes each", minutes)
	if len(proxies) == 0 {
		slog.Warn("IBRAMENU_TRUSTED_PROXIES is not set, so everyone behind a reverse proxy or tunnel counts as one visitor")
	}
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(stopCtx)
	<-done
	return nil
}

// describeCertificate prints what a person compares with their browser.
func describeCertificate(certificates *webtls.Certificates) error {
	if certificates == nil {
		fmt.Println("HTTPS is turned off (IBRAMENU_HTTPS=off).")
		return nil
	}
	info := certificates.Info()
	kind := "made by IBRAMENU"
	if info.Own {
		kind = "your own"
	}
	fmt.Printf("Certificate:           %s\nValid until:           %s\nNames and addresses:   %s\nFingerprint (SHA-256): %s\n",
		kind, info.NotAfter.Local().Format("2 January 2006"), strings.Join(info.Names, ", "), info.Fingerprint)
	return nil
}

// healthcheck asks the running server whether it works. Container software
// uses it, because the image has no other program that could ask.
func healthcheck(ctx context.Context, listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "localhost" // the server listens on every address
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/api/v1/health", nil)
	if err != nil {
		return err
	}
	response, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the server answered with code %d", response.StatusCode)
	}
	return nil
}

// printLicences prints IBRAMENU's own licence and the licences of what it is
// built with. Both are inside the program with the web interface, which also
// serves them, so that every copy of IBRAMENU carries them.
func printLicences(w io.Writer) error {
	for _, name := range []string{"license.txt", "third-party-licenses.txt"} {
		text, err := fs.ReadFile(web.Files(), name)
		if err != nil {
			return errors.New("this build has no web interface inside, and the licences are part of it. Build it with: make build")
		}
		fmt.Fprintf(w, "%s\n\n", text)
	}
	return nil
}
