// Command ibramenu runs the IBRAMENU 3.0 server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/auth"
	"github.com/ibracorp/ibramenu/platform/internal/config"
	"github.com/ibracorp/ibramenu/platform/internal/proxmox"
	"github.com/ibracorp/ibramenu/platform/internal/secrets"
	"github.com/ibracorp/ibramenu/platform/internal/server"
	"github.com/ibracorp/ibramenu/platform/internal/store"
	"github.com/ibracorp/ibramenu/platform/web"
)

// version is set when a release is built.
var version = "3.0.0-dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("IBRAMENU stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "reset-password" {
		return errors.New("usage: ibramenu [reset-password]")
	}

	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}

	db, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return fmt.Errorf("open the database: %w", err)
	}
	defer db.Close()

	if len(args) == 1 {
		name, password, err := auth.ResetPassword(ctx, db)
		if err != nil {
			return err
		}
		fmt.Printf("Name:         %s\nNew password: %s\n", name, password)
		return nil
	}

	authService, err := auth.New(ctx, db)
	if err != nil {
		return err
	}

	box, err := secrets.Load(cfg.KeyFile)
	if err != nil {
		return fmt.Errorf("open the key file: %w", err)
	}

	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           server.New(version, db, authService, proxmox.NewService(db, box), web.Files()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(listener) }()
	slog.Info("IBRAMENU is running", "version", version, "address", "http://"+listener.Addr().String())
	if code := authService.SetupCode(); code != "" {
		slog.Info("open the address to set up IBRAMENU", "setup code", code)
	}
	if address, ok := listener.Addr().(*net.TCPAddr); ok && !address.IP.IsLoopback() {
		slog.Warn("other computers can connect, and passwords are not encrypted on the way: use a reverse proxy with HTTPS")
	}

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	// Let requests that are under way finish before the database closes.
	slog.Info("IBRAMENU is stopping")
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(stopCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
