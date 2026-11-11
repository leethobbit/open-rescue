// Command openrescue runs the Open Rescue web app for one rescue.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // time zones work on Windows and in scratch containers

	"github.com/leethobbit/open-rescue/internal/app"
	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/db"
	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/version"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "openrescue:", err)
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string) bool {
	v := strings.ToLower(os.Getenv(key))
	return v == "1" || v == "true" || v == "yes"
}

func run() error {
	addr := flag.String("addr", envOr("OPENRESCUE_ADDR", ":8080"), "listen address (env OPENRESCUE_ADDR)")
	dataDir := flag.String("data", envOr("OPENRESCUE_DATA", "data"), "data directory for the database, files and backups (env OPENRESCUE_DATA)")
	trustProxy := flag.Bool("trust-proxy", envBool("OPENRESCUE_TRUST_PROXY"), "trust X-Forwarded-* headers from a reverse proxy (env OPENRESCUE_TRUST_PROXY)")
	secureCookies := flag.Bool("secure-cookies", envBool("OPENRESCUE_SECURE_COOKIES"), "always mark cookies Secure (env OPENRESCUE_SECURE_COOKIES)")
	healthcheck := flag.Bool("healthcheck", false, "probe /healthz on -addr and exit 0 if healthy (for container health checks)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		v := version.Get()
		fmt.Printf("Open Rescue %s\nbuilt from commit time %s with %s\n", v, v.BuiltAt, v.GoVersion)
		return nil
	}
	if *healthcheck {
		return probe(*addr)
	}

	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	for _, dir := range []string{*dataDir, filepath.Join(*dataDir, "files"), filepath.Join(*dataDir, "backups")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}
	dbPath := filepath.Join(*dataDir, "openrescue.db")
	database, err := db.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer database.Close()
	if err := db.Migrate(ctx, database); err != nil {
		return err
	}
	st := store.New(database)

	lib, libHash, err := library.Load()
	if err != nil {
		return fmt.Errorf("species library: %w", err)
	}
	if changed, err := st.SyncLibrary(ctx, lib, libHash, time.Now()); err != nil {
		return fmt.Errorf("syncing species library: %w", err)
	} else if changed {
		log.Info("species library synced", "species", len(lib))
	}

	org, err := st.Org(ctx)
	if err != nil {
		return err
	}
	cfg := app.Config{TrustProxy: *trustProxy, SecureCookies: *secureCookies, DataDir: *dataDir}
	if !org.SetupDone() {
		code, err := auth.NewSetupCode()
		if err != nil {
			return err
		}
		cfg.SetupCode = code
		printSetupBanner(*addr, code)
	}

	a, err := app.New(ctx, st, auth.Hasher{}, log, cfg, lib)
	if err != nil {
		return err
	}
	go a.PurgeSessionsLoop(ctx)

	srv := &http.Server{
		Addr:              *addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second, // photo uploads on slow phones
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("Open Rescue is running", "version", version.Get().String(), "addr", *addr, "data", *dataDir)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("server: %w", err)
		}
	case <-ctx.Done():
		log.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
	}
	return nil
}

// probe calls the local health endpoint; distroless images have no curl.
func probe(addr string) error {
	host := addr
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + host + "/healthz")
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: status %d", res.StatusCode)
	}
	return nil
}

// printSetupBanner shows the one-time setup code where a non-technical person
// running the program will see it: plainly, on stdout, not buried in log fields.
func printSetupBanner(addr, code string) {
	host := addr
	if strings.HasPrefix(host, ":") {
		host = "localhost" + host
	}
	fmt.Printf(`
  ==========================================================
    Open Rescue is ready to set up.

    1. Open  http://%s/setup  in your web browser
    2. Enter this setup code:   %s

    The code changes every time Open Rescue restarts,
    until setup is finished.
  ==========================================================

`, host, code)
}
