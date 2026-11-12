// Command openrescue runs the Open Rescue web app for one rescue.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // time zones work on Windows and in scratch containers

	"github.com/leethobbit/open-rescue/internal/app"
	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/backup"
	"github.com/leethobbit/open-rescue/internal/db"
	"github.com/leethobbit/open-rescue/internal/demo"
	"github.com/leethobbit/open-rescue/internal/library"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/version"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "\nOpen Rescue stopped:", err)
		// When double-clicked on Windows the console closes on exit, hiding the
		// error. Keep it open until the person has read it.
		if runtime.GOOS == "windows" {
			fmt.Fprintln(os.Stderr, "\nPress Enter to close this window.")
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
		os.Exit(1)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	switch strings.ToLower(os.Getenv(key)) {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	return def
}

func run() error {
	addr := flag.String("addr", envOr("OPENRESCUE_ADDR", ":8080"), "listen address (env OPENRESCUE_ADDR)")
	dataDir := flag.String("data", envOr("OPENRESCUE_DATA", "data"), "data folder for the database and photos (env OPENRESCUE_DATA)")
	backupDir := flag.String("backup-dir", envOr("OPENRESCUE_BACKUP_DIR", ""), "folder for daily backups; may be a OneDrive/Google Drive folder (default <data>/backups) (env OPENRESCUE_BACKUP_DIR)")
	trustProxy := flag.Bool("trust-proxy", envBool("OPENRESCUE_TRUST_PROXY", false), "trust X-Forwarded-* headers from a reverse proxy (env OPENRESCUE_TRUST_PROXY)")
	secureCookies := flag.Bool("secure-cookies", envBool("OPENRESCUE_SECURE_COOKIES", false), "always mark cookies Secure (env OPENRESCUE_SECURE_COOKIES)")
	openBrowser := flag.Bool("open", envBool("OPENRESCUE_OPEN", runtime.GOOS == "windows"), "open the browser on start (default on Windows) (env OPENRESCUE_OPEN)")
	healthcheck := flag.Bool("healthcheck", false, "probe /healthz on -addr and exit 0 if healthy (for container health checks)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	demoMode := flag.Bool("demo", envBool("OPENRESCUE_DEMO", false), "run a demo rescue with made-up data in a throwaway folder, deleted on exit; can't be combined with -data (env OPENRESCUE_DEMO)")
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

	// Demo data never mixes with real records: it always gets its own
	// throwaway folder, removed when Open Rescue stops.
	if *demoMode {
		explicit := false
		flag.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "data" || f.Name == "backup-dir" })
		if explicit {
			return errors.New("-demo uses its own throwaway folder; leave out -data and -backup-dir")
		}
		tmp, err := os.MkdirTemp("", "openrescue-demo-")
		if err != nil {
			return fmt.Errorf("creating the demo folder: %w", err)
		}
		defer os.RemoveAll(tmp)
		*dataDir, *backupDir = tmp, ""
	}
	if *backupDir == "" {
		*backupDir = filepath.Join(*dataDir, "backups")
	}
	for _, dir := range []string{*dataDir, filepath.Join(*dataDir, "files"), *backupDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("creating folder %s: %w", dir, err)
		}
	}

	// Claim the port first, so "already running" is reported before anything else.
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		if isAddrInUse(err) {
			return fmt.Errorf("port %s is already in use. Is Open Rescue already running in another window? "+
				"If another program uses that port, start Open Rescue with -addr :8081", portOf(*addr))
		}
		return fmt.Errorf("listening on %s: %w", *addr, err)
	}

	database, err := db.Open(ctx, filepath.Join(*dataDir, "openrescue.db"))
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
	cfg := app.Config{TrustProxy: *trustProxy, SecureCookies: *secureCookies, DataDir: *dataDir, Demo: *demoMode}
	if *demoMode {
		// Demo users sign in with a button per role; this password is never shown.
		secret, _, err := auth.NewToken()
		if err != nil {
			return err
		}
		hash, err := auth.Hasher{}.Hash(secret)
		if err != nil {
			return err
		}
		if cfg.DemoUsers, err = demo.Start(ctx, st, filepath.Join(*dataDir, "files"), time.Now(), uint64(time.Now().UnixNano()), hash); err != nil {
			return fmt.Errorf("demo data: %w", err)
		}
		log.Info("demo rescue ready")
	}

	bk := &backup.Manager{DB: database, Dir: *backupDir, FilesDir: filepath.Join(*dataDir, "files"), Keep: 14,
		Log: log, Now: time.Now}
	cfg.Backups = bk
	if !*demoMode {
		go bk.Loop(ctx)
	}

	org, err := st.Org(ctx)
	if err != nil {
		return err
	}
	if !org.SetupDone() {
		code, err := auth.NewSetupCode()
		if err != nil {
			return err
		}
		cfg.SetupCode = code
	}

	a, err := app.New(ctx, st, auth.Hasher{}, log, cfg, lib)
	if err != nil {
		return err
	}
	go a.PurgeSessionsLoop(ctx)

	srv := &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second, // photo uploads on slow phones
		WriteTimeout:      60 * time.Second, // large downloads extend their own deadline
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	local := "http://localhost:" + portOf(*addr)
	if *demoMode {
		printDemoBanner(*addr)
	} else {
		printBanner(*addr, cfg.SetupCode, *dataDir, *backupDir)
	}
	log.Info("Open Rescue is running", "version", version.Get().String(), "addr", *addr, "data", *dataDir)
	if *openBrowser {
		target := local + "/"
		if cfg.SetupCode != "" {
			target = local + "/setup"
		}
		openURL(target)
	}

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

func isAddrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "address already in use") || strings.Contains(msg, "Only one usage of each socket address")
}

func portOf(addr string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil && p != "" {
		return p
	}
	return "8080"
}

// virtualAdapter matches network adapters phones can never reach (WSL,
// Hyper-V, Docker, VPN and VM adapters), which would only confuse people.
var virtualAdapter = []string{"vethernet", "wsl", "hyper-v", "docker", "virtualbox", "vmware", "vbox",
	"loopback", "tailscale", "zerotier", "wireguard", "npcap", "bluetooth"}

// lanAddresses lists private IPv4 addresses on connected physical adapters,
// which phones and other computers on the same network can use.
func lanAddresses() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
next:
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || ifc.Flags&net.FlagRunning == 0 {
			continue
		}
		name := strings.ToLower(ifc.Name)
		for _, v := range virtualAdapter {
			if strings.Contains(name, v) {
				continue next
			}
		}
		if strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "virbr") {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if ip4 := ipn.IP.To4(); ip4 != nil && ip4.IsPrivate() {
					out = append(out, ip4.String())
				}
			}
		}
	}
	return out
}

// printBanner tells a non-technical person what to do next, in plain words on
// stdout rather than buried in log fields.
func printBanner(addr, setupCode, dataDir, backupDir string) {
	port := portOf(addr)
	host, _, _ := net.SplitHostPort(addr)
	var b strings.Builder
	b.WriteString("\n  ==========================================================\n")
	fmt.Fprintf(&b, "    Open Rescue %s is running.\n\n", version.Get())
	fmt.Fprintf(&b, "    On this computer:   http://localhost:%s\n", port)
	if host == "" || host == "0.0.0.0" {
		for _, ip := range lanAddresses() {
			fmt.Fprintf(&b, "    On phones and other computers on this network:\n                        http://%s:%s\n", ip, port)
		}
	}
	if setupCode != "" {
		b.WriteString("\n    First time? Open the address above and enter\n")
		fmt.Fprintf(&b, "    this setup code:    %s\n", setupCode)
		b.WriteString("    (It changes each time Open Rescue starts, until setup is done.)\n")
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		fmt.Fprintf(&b, "\n    Your data:          %s\n", abs)
	}
	if abs, err := filepath.Abs(backupDir); err == nil {
		fmt.Fprintf(&b, "    Daily backups:      %s\n", abs)
	}
	b.WriteString("\n    Keep this window open while people use Open Rescue.\n")
	b.WriteString("    Closing it stops Open Rescue.\n")
	b.WriteString("  ==========================================================\n\n")
	fmt.Print(b.String())
}

func printDemoBanner(addr string) {
	var b strings.Builder
	b.WriteString("\n  ==========================================================\n")
	fmt.Fprintf(&b, "    Open Rescue %s DEMO is running.\n\n", version.Get())
	fmt.Fprintf(&b, "    Open:  http://localhost:%s\n\n", portOf(addr))
	b.WriteString("    Everything in the demo is made up. It lives in a\n")
	b.WriteString("    throwaway folder that is deleted when this stops,\n")
	b.WriteString("    so nothing you do here is kept.\n")
	b.WriteString("  ==========================================================\n\n")
	fmt.Print(b.String())
}

func openURL(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		slog.Info("could not open a browser; open the address shown above", "err", err)
	}
}

// probe calls the local health endpoint; distroless images have no curl.
func probe(addr string) error {
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://127.0.0.1:" + portOf(addr) + "/healthz")
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: status %d", res.StatusCode)
	}
	return nil
}
