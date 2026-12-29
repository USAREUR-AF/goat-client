// Package main is the goat-client daemon binary.
//
// Drives wireguard-go (or kernel WG on Linux, Phase 2) for the wg-cp0
// outer tunnel. Consumes the offline-CA-signed CBOR bundle for
// onboarding. Exposes a JSON-RPC IPC endpoint (Unix-domain socket on
// Linux/macOS, named pipe on Windows) for the GUI / mobile shells.
//
// Desktop deployments run goat-clientd as a system service (systemd
// unit on Linux, launchd LaunchDaemon on macOS, Windows Service on
// Windows) via packaging. Mobile deployments link the
// internal/* packages directly via gomobile.
//
// v0.2: goat-clientd has no Fyne dependency and can be
// shipped in a goat-client-headless package alongside a systemd unit
// only — no GUI on the box. The --headless flag is a no-op today (the
// daemon never had a GUI), kept as an explicit marker for ops scripts
// and the systemd-unit template. The --import-bundle flag adds a
// one-shot mode: validate the bundle against the trust roots, persist
// it, restart the active subsystems per the active mode, and exit.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/USAREUR-AF/goat-client/internal/bundle"
	"github.com/USAREUR-AF/goat-client/internal/daemon"
	"github.com/USAREUR-AF/goat-client/internal/ipc"
	"github.com/USAREUR-AF/goat-client/internal/mode"
)

type daemonFlags struct {
	bundlePath       string
	trustRootsPath   string
	socketPath       string
	socketGroup      string
	configPath       string
	mode             string
	headless         bool
	importBundlePath string
	autoConnect      bool
}

func newFlagSet(name string, out *daemonFlags) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.StringVar(&out.bundlePath, "bundle", daemon.DefaultBundlePath(), "path to persisted CBOR bundle")
	fs.StringVar(&out.trustRootsPath, "trust-roots", daemon.DefaultTrustRootsPath(), "path to PEM file containing offline-CA Ed25519 public keys")
	fs.StringVar(&out.socketPath, "socket", daemon.DefaultSocketPath(), "IPC endpoint (Unix socket path or Windows named-pipe name)")
	fs.StringVar(&out.socketGroup, "socket-group", "", "optional OS group allowed to connect and invoke mutating IPC methods (Unix socket mode 0660; empty keeps 0600)")
	fs.StringVar(&out.configPath, "config", mode.DefaultConfigPath(), "path to goat-client config.toml (v0.2 mode selector)")
	fs.StringVar(&out.mode, "mode", "", "v0.2 active mode override (wg-cp0-only|netbird-only|combined); empty = use --config file")
	fs.BoolVar(&out.headless, "headless", false, "explicit marker for headless deployments (no-op — goat-clientd never imports a GUI)")
	fs.StringVar(&out.importBundlePath, "import-bundle", "", "one-shot: validate + persist the bundle at this path, then exit 0 (no IPC server)")
	fs.BoolVar(&out.autoConnect, "auto-connect", true, "after loading a persisted bundle, bring the active mode's subsystems up automatically (idempotent; no-op if already connected or no bundle). Disable for GUI installs where the user clicks Connect explicitly.")
	return fs
}

func main() {
	var flags daemonFlags
	fs := newFlagSet(os.Args[0], &flags)
	if err := fs.Parse(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(2)
	}

	_ = flags.headless // accepted for explicit operator-facing clarity

	log.SetFlags(0)
	log.SetPrefix("goat-clientd: ")

	trustRoots, err := loadTrustRoots(flags.trustRootsPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "trust roots: %v\n", err)
		os.Exit(2)
	}

	var initialMode mode.Mode
	if flags.mode != "" {
		m, err := mode.Parse(flags.mode)
		if err != nil {
			fmt.Fprintf(os.Stderr, "--mode: %v\n", err)
			os.Exit(2)
		}
		initialMode = m
	}

	var trustedUID uint32
	if uid := os.Getuid(); uid >= 0 {
		trustedUID = uint32(uid)
	}

	d, err := daemon.New(daemon.Config{
		BundlePath:  flags.bundlePath,
		SocketPath:  flags.socketPath,
		SocketGroup: flags.socketGroup,
		TrustRoots:  trustRoots,
		TrustedUid:  trustedUID,
		LogTailSize: 256,
		ConfigPath:  flags.configPath,
		InitialMode: initialMode,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "daemon init: %v\n", err)
		os.Exit(1)
	}

	// One-shot --import-bundle mode: validate + persist + bring up active
	// subsystems, then exit. No IPC server runs. Useful for fresh-box
	// bringup playbooks where the operator drops a bundle file in place
	// and wants a single command to take it from "file on disk" to
	// "tunnels up".
	if flags.importBundlePath != "" {
		if err := runImportBundleOneShot(d, flags.importBundlePath); err != nil {
			fmt.Fprintf(os.Stderr, "import-bundle: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if err := d.LoadPersistedBundle(); err != nil {
		log.Printf("load persisted bundle: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		log.Print("shutdown signal received")
		cancel()
	}()

	go func() {
		if err := d.ServeIPC(ctx); err != nil {
			log.Printf("ipc serve: %v", err)
			cancel()
		}
	}()

	// Auto-connect on startup so a persisted-bundle box reaches
	// tunnels-up without requiring a GUI or external connect-trigger
	// (closes the headless install gap — verdict-gate (e) needs this).
	// "No bundle loaded" returns an error from Connect which we log
	// and treat as non-fatal — the daemon stays alive listening for
	// IPC ImportBundle followed by Connect from a client. Idempotent:
	// if the GUI also fires Connect, the second call is a no-op.
	if flags.autoConnect {
		go func() {
			if err := d.Connect(ctx); err != nil {
				log.Printf("startup auto-connect: %v (daemon idle; send connect via IPC after bundle import)", err)
			}
		}()
	}

	<-ctx.Done()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := d.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}

// runImportBundleOneShot reads a CBOR bundle file, hands it to the
// daemon's ImportBundle handler (which validates + persists + configures
// the tunnel), then brings the active mode's subsystems up + exits.
// Exits 0 on success, 1 on any error. Designed for `goat-clientd
// --import-bundle /path/to/bundle.cbor` invocations from install
// scripts and ops runbooks.
func runImportBundleOneShot(d *daemon.Daemon, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("read bundle file: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	reply, err := d.ImportBundle(ctx, ipc.ImportBundleRequest{BundleBytes: raw})
	if err != nil {
		return fmt.Errorf("import: %w", err)
	}
	log.Printf("imported: device=%s site=%s expires=%s endpoints=%d",
		reply.DeviceID, reply.Site,
		reply.ExpiresAt.UTC().Format(time.RFC3339), reply.EndpointsCount)
	// Bring up active-mode subsystems so the operator can verify with one
	// invocation. Errors here are non-fatal for the one-shot — the
	// bundle is already persisted and the next start will retry.
	if err := d.Connect(ctx); err != nil {
		log.Printf("post-import connect: %v (bundle is persisted; retry via daemon start)", err)
	} else {
		log.Print("active mode subsystems up")
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := d.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	return nil
}

// loadTrustRoots reads the configured PEM file. Missing file is fatal:
// without trust roots, every importBundle is rejected, which is a
// misconfiguration the operator must fix before the daemon is useful.
func loadTrustRoots(path string) (*bundle.TrustRoots, error) {
	if path == "" {
		return nil, errors.New("trust-roots path required")
	}
	tr, err := bundle.LoadTrustRootsFromFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("trust-roots file %s does not exist (drop the offline-CA Ed25519 pubkey PEM there)", path)
		}
		return nil, err
	}
	return tr, nil
}
