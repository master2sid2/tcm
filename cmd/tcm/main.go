// Command tcm is the Traefik Config Manager: it aggregates the routers of several app-server
// Traefik instances and serves a dynamic configuration to a central (LB) Traefik.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/master2sid2/tcm/internal/api"
	"github.com/master2sid2/tcm/internal/auth"
	"github.com/master2sid2/tcm/internal/certs"
	"github.com/master2sid2/tcm/internal/config"
	"github.com/master2sid2/tcm/internal/discovery"
	"github.com/master2sid2/tcm/internal/logging"
	"github.com/master2sid2/tcm/internal/store"
	"github.com/master2sid2/tcm/web"
)

// version is set at build time with -ldflags "-X main.version=..."; without it the VCS
// revision embedded by the Go toolchain is used (e.g. "dev-73d508b-dirty").
var version = "dev"

func init() {
	if version != "dev" {
		return
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	// "go install github.com/master2sid2/tcm/cmd/tcm@v1.2.3" records the module
	// version instead of VCS data.
	if v := info.Main.Version; v != "" && v != "(devel)" {
		version = v
		return
	}
	var rev string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) >= 7 {
		version = "dev-" + rev[:7]
		if dirty {
			version += "-dirty"
		}
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "tcm:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version":
			fmt.Println(version)
			return nil
		case "healthcheck":
			return healthcheck(os.Args[2:])
		case "reset-password":
			return resetPassword(os.Args[2:])
		}
	}
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return err
	}
	logs, err := logging.New(cfg)
	if err != nil {
		return err
	}
	defer logs.Close()
	log := logs.App

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	poller := discovery.NewPoller(st, log, cfg.PollInterval, cfg.PollTimeout)
	srv, err := api.New(ctx, api.Deps{
		Config: cfg, Store: st, Log: log, Access: logs.Access, Poller: poller, Certs: certs.NewManager(st), Web: web.FS(), Version: version,
	})
	if err != nil {
		return err
	}

	// Reopen log files on SIGHUP (logrotate).
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			if err := logs.Reopen(); err != nil {
				log.Error("reopen logs", "err", err)
			} else {
				log.Info("log files reopened")
			}
		}
	}()

	go poller.Run(ctx)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
				_ = st.PurgeExpiredSessions(ctx)
			}
		}
	}()

	hs := &http.Server{
		Addr:              cfg.Listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("tcm started", "version", version, "listen", cfg.Listen, "db", cfg.DBPath)
		errc <- hs.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return hs.Shutdown(shutCtx)
}

// healthcheck probes /healthz of a running instance (for a container HEALTHCHECK without curl).
func healthcheck(args []string) error {
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return err
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: HTTP %d", resp.StatusCode)
	}
	return nil
}

// resetPassword sets a new random password for a user, re-enables the account and ends its sessions.
// Usage: tcm reset-password [flags] <username>   (flags/env select the database as for the server)
func resetPassword(args []string) error {
	cfg, err := config.Load(args)
	if err != nil {
		return err
	}
	if len(cfg.Args) != 1 {
		return errors.New("usage: tcm reset-password [flags] <username>")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()
	u, err := st.GetUserByName(ctx, cfg.Args[0])
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			users, _ := st.ListUsers(ctx)
			names := make([]string, 0, len(users))
			for _, x := range users {
				names = append(names, x.Username)
			}
			return fmt.Errorf("user %q not found (existing: %v)", cfg.Args[0], names)
		}
		return err
	}
	pw := auth.RandomToken(12)
	if u.PasswordHash, err = auth.HashPassword(pw); err != nil {
		return err
	}
	u.Disabled = false
	if err := st.UpdateUser(ctx, u); err != nil {
		return err
	}
	if err := st.DeleteUserSessions(ctx, u.ID, ""); err != nil {
		return err
	}
	fmt.Printf("New password for %s: %s\nChange it after signing in (Account page).\n", u.Username, pw)
	return nil
}
