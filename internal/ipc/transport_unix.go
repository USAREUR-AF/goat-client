//go:build unix

package ipc

import (
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
)

// LookupGroupGID resolves an OS group name to its numeric GID.
func LookupGroupGID(name string) (uint32, error) {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, fmt.Errorf("lookup socket group %q: %w", name, err)
	}
	gid, err := strconv.ParseUint(g.Gid, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("parse gid for group %q (%q): %w", name, g.Gid, err)
	}
	return uint32(gid), nil
}

// Listen creates a Unix-domain-socket listener at the given path. Removes
// any stale socket file and sets mode 0600 so only the owning uid can
// connect (the kernel enforces this on connect).
func Listen(socketPath string) (net.Listener, error) {
	return ListenWithOptions(socketPath, ListenOptions{})
}

// ListenWithOptions creates a Unix-domain-socket listener with optional
// group ownership and mode 0660 when opts.Group is non-empty. When
// opts.Group is empty, behaves identically to Listen (mode 0600).
func ListenWithOptions(socketPath string, opts ListenOptions) (net.Listener, error) {
	var targetGID uint32
	hasGroup := opts.Group != ""
	if hasGroup {
		gid, err := LookupGroupGID(opts.Group)
		if err != nil {
			return nil, err
		}
		targetGID = gid
	}

	dirMode := os.FileMode(0o700)
	if hasGroup {
		// Match systemd RuntimeDirectoryMode=0755 and the macOS postinstall
		// script so group peers can traverse a recreated socket directory
		// even when the parent directory's group differs (e.g. /var/run on
		// macOS is root:daemon). The 0660 socket enforces access control.
		dirMode = 0o755
	}
	if err := os.MkdirAll(filepath.Dir(socketPath), dirMode); err != nil {
		return nil, fmt.Errorf("mkdir socket dir: %w", err)
	}
	// Best-effort cleanup of a stale socket. If a different process is
	// listening, Listen below will fail with EADDRINUSE — we don't try to
	// distinguish stale-vs-live here; that's the operator's job.
	if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("clean stale socket: %w", err)
	}
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("listen unix: %w", err)
	}
	// Tighten to 0600 immediately before changing group so there is no
	// window where an unintended group holds write access.
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("chmod socket: %w", err)
	}
	if hasGroup {
		// Skip Chown when the socket already belongs to targetGID (e.g.
		// Linux systemd unit with Group=goat-client) so unprivileged
		// services without CAP_CHOWN succeed cleanly.
		fi, err := os.Stat(socketPath)
		if err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("stat socket: %w", err)
		}
		needChown := true
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Gid == targetGID {
			needChown = false
		}
		if needChown {
			// os.Chown takes an int, which is 32 bits wide on some platforms.
			if targetGID > math.MaxInt32 {
				_ = ln.Close()
				return nil, fmt.Errorf("socket group %q: gid %d out of range", opts.Group, targetGID)
			}
			if err := os.Chown(socketPath, -1, int(targetGID)); err != nil {
				_ = ln.Close()
				return nil, fmt.Errorf("chown socket group %q (gid %d): %w", opts.Group, targetGID, err)
			}
		}
		//nolint:gosec // G302: intentional 0660 for explicit --socket-group peer access
		if err := os.Chmod(socketPath, 0o660); err != nil {
			_ = ln.Close()
			return nil, fmt.Errorf("chmod socket 0660: %w", err)
		}
	}
	return ln, nil
}

// peerCreds extracts the uid + pid from the peer end of a Unix socket
// connection. Per-OS impl in transport_unix_linux.go / transport_unix_darwin.go.
func peerCreds(conn net.Conn) (PeerCreds, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return PeerCreds{}, fmt.Errorf("not a unix conn: %T", conn)
	}
	return peerCredsUnix(uc)
}

// Dial connects to a Unix-domain-socket IPC endpoint. Used by the GUI
// (Fyne) and by the integration test client.
func Dial(socketPath string) (net.Conn, error) {
	return net.Dial("unix", socketPath)
}
