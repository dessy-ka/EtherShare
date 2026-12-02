package connection

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
)

// Listener accepts inbound TCP peer connections on the selected Ethernet interface.
type Listener struct {
	logger *slog.Logger

	mu       sync.Mutex
	listener net.Listener
	port     int
}

// NewListener creates a new TCP Listener.
func NewListener(logger *slog.Logger) *Listener {
	if logger == nil {
		logger = slog.Default()
	}
	return &Listener{
		logger: logger.With("component", "connection.listener"),
	}
}

// Start binds a TCP listener on bindAddr:port (falls back to an ephemeral port if port is occupied).
func (l *Listener) Start(ctx context.Context, bindAddr string, port int) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.listener != nil {
		return nil
	}

	networkType := "tcp"
	if ip := net.ParseIP(bindAddr); ip != nil {
		if ip.To4() != nil {
			networkType = "tcp4"
		} else {
			networkType = "tcp6"
		}
	}

	addr := net.JoinHostPort(bindAddr, strconv.Itoa(port))
	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, networkType, addr)
	if err != nil && port != 0 {
		// Spec §5.1: If the default TCP port is unavailable, select an available port.
		l.logger.Warn("default port unavailable, selecting ephemeral port", "port", port, "error", err)
		addr = net.JoinHostPort(bindAddr, "0")
		ln, err = lc.Listen(ctx, networkType, addr)
	}
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	l.listener = ln
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		l.port = tcpAddr.Port
	}
	l.logger.Info("TCP listener started", "addr", ln.Addr().String())
	return nil
}

// Accept waits for and returns the next inbound connection.
func (l *Listener) Accept() (net.Conn, error) {
	l.mu.Lock()
	ln := l.listener
	l.mu.Unlock()
	if ln == nil {
		return nil, fmt.Errorf("listener not started")
	}
	return ln.Accept()
}

// Stop closes the TCP listener.
func (l *Listener) Stop() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.listener != nil {
		err := l.listener.Close()
		l.listener = nil
		l.port = 0
		return err
	}
	return nil
}

// Addr returns the bound network address, or nil if not listening.
func (l *Listener) Addr() net.Addr {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.listener == nil {
		return nil
	}
	return l.listener.Addr()
}

// Port returns the actual bound TCP port.
func (l *Listener) Port() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.port
}
