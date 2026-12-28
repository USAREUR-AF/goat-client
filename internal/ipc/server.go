package ipc

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
)

// Server accepts inbound IPC connections and dispatches each to a
// Dispatcher. The transport (Unix domain socket, Windows named pipe) is
// supplied by the caller as a net.Listener via Listen — the per-OS
// listener-construction lives in transport_unix.go / transport_windows.go.
type Server struct {
	handler Handler
	policy  AuthPolicy

	mu     sync.Mutex
	ln     net.Listener
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewServer creates a Server using the legacy bare trustedUid
// convention (passing 0 disables uid enforcement for tests). Production
// callers should use NewServerWithPolicy so UID 0 (root) is not treated
// as allow-all.
func NewServer(h Handler, trustedUid uint32) *Server {
	return NewServerWithPolicy(h, AuthPolicy{
		AllowAll:   trustedUid == 0,
		TrustedUID: trustedUid,
	})
}

// NewServerWithPolicy creates a Server with an explicit peer
// authorization policy.
func NewServerWithPolicy(h Handler, policy AuthPolicy) *Server {
	return &Server{handler: h, policy: policy}
}

// Serve takes ownership of the listener and accepts connections until
// ctx is cancelled or the listener errors. Each connection runs in its
// own goroutine.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.ln = ln
	s.cancel = cancel
	s.mu.Unlock()

	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				s.wg.Wait()
				return nil //nolint:nilerr // Accept failure on cancelled ctx is graceful shutdown
			}
			if errors.Is(err, net.ErrClosed) {
				s.wg.Wait()
				return nil //nolint:nilerr // listener closed by Stop() is graceful shutdown
			}
			return fmt.Errorf("accept: %w", err)
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer conn.Close()
			creds, err := peerCreds(conn)
			if err != nil {
				log.Printf("ipc: peer creds lookup failed: %v", err)
				return
			}
			d := NewDispatcherWithPolicy(s.handler, creds, s.policy)
			if err := d.Serve(ctx, conn, conn); err != nil {
				log.Printf("ipc: dispatcher exited: %v", err)
			}
		}()
	}
}

// Close stops accepting new connections and waits for in-flight
// dispatchers to finish.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	ln := s.ln
	s.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	s.wg.Wait()
	return nil
}
