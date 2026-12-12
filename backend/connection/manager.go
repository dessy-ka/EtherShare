package connection

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"
)

// Manager coordinates the TCP listener, outbound dialing, and active peer sessions.
type Manager struct {
	listener *Listener
	dialer   *Dialer
	logger   *slog.Logger

	mu       sync.RWMutex
	sessions map[string]*Session // keyed by Session.ID
	onNew    []func(*Session)
	cancel   context.CancelFunc
	running  bool

	maxInbound int // concurrent inbound sessions allowed
}

// defaultMaxInbound bounds simultaneous inbound connections so a misbehaving computer
// cannot exhaust memory with half-open handshakes.
const defaultMaxInbound = 64

// NewManager creates a new connection Manager.
func NewManager(logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		listener:   NewListener(logger),
		dialer:     NewDialer(5*time.Second, logger),
		logger:     logger.With("component", "connection.manager"),
		sessions:   make(map[string]*Session),
		maxInbound: defaultMaxInbound,
	}
}

// Start begins listening for inbound peer connections on bindAddr:port.
func (m *Manager) Start(ctx context.Context, bindAddr string, port int) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	if err := m.listener.Start(ctx, bindAddr, port); err != nil {
		m.mu.Unlock()
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.running = true
	m.mu.Unlock()

	go m.acceptLoop(runCtx)
	return nil
}

// Stop closes the listener and all active sessions.
func (m *Manager) Stop() error {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.running = false
	sessions := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.sessions = make(map[string]*Session)
	m.mu.Unlock()

	for _, s := range sessions {
		_ = s.Close()
	}
	return m.listener.Stop()
}

// ListeningPort returns the actual bound TCP port.
func (m *Manager) ListeningPort() int {
	return m.listener.Port()
}

// ListeningAddr returns the bound TCP address string, or empty if stopped.
func (m *Manager) ListeningAddr() string {
	addr := m.listener.Addr()
	if addr == nil {
		return ""
	}
	return addr.String()
}

// Connect establishes an outbound TCP session to a peer.
func (m *Manager) Connect(ctx context.Context, peerIP net.IP, port int, localIPv6IfIndex uint32) (*Session, error) {
	conn, err := m.dialer.Dial(ctx, peerIP, port, localIPv6IfIndex)
	if err != nil {
		return nil, err
	}

	sess := NewSession(conn, "outbound", m.logger)
	m.register(sess)
	return sess, nil
}

// GetSession returns an active session for the given PeerID, if one exists.
func (m *Manager) GetSession(peerID string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, s := range m.sessions {
		if s.PeerID == peerID && s.IsAlive() {
			return s, true
		}
	}
	return nil, false
}

// GetActiveSessions returns all currently alive sessions.
func (m *Manager) GetActiveSessions() []*Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*Session
	for _, s := range m.sessions {
		if s.IsAlive() {
			out = append(out, s)
		}
	}
	return out
}

// CloseSession closes and removes a session by Session.ID.
func (m *Manager) CloseSession(sessionID string) error {
	m.mu.Lock()
	s, ok := m.sessions[sessionID]
	if ok {
		delete(m.sessions, sessionID)
	}
	m.mu.Unlock()

	if ok {
		return s.Close()
	}
	return nil
}

// OnNewSession registers a handler for newly accepted inbound sessions.
func (m *Manager) OnNewSession(handler func(*Session)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onNew = append(m.onNew, handler)
}

func (m *Manager) acceptLoop(ctx context.Context) {
	backoff := 50 * time.Millisecond
	for {
		conn, err := m.listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			// A transient failure (for example running out of file handles) must not
			// stop the app from ever receiving again: back off and keep accepting.
			m.logger.Warn("accept error, retrying", "error", err, "backoff", backoff)
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 50 * time.Millisecond

		if m.inboundCount() >= m.maxInbound {
			m.logger.Warn("too many inbound connections; refusing one", "remote", conn.RemoteAddr())
			_ = conn.Close()
			continue
		}

		sess := NewSession(conn, "inbound", m.logger)
		m.register(sess)
		m.mu.RLock()
		handlers := append([]func(*Session){}, m.onNew...)
		m.mu.RUnlock()

		for _, h := range handlers {
			go h(sess)
		}
	}
}

// register tracks a session until it is closed, so finished transfers do not accumulate.
func (m *Manager) register(sess *Session) {
	m.mu.Lock()
	m.sessions[sess.ID] = sess
	m.mu.Unlock()
	sess.SetOnClose(func() {
		m.mu.Lock()
		delete(m.sessions, sess.ID)
		m.mu.Unlock()
	})
}

func (m *Manager) inboundCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, s := range m.sessions {
		if s.Direction == "inbound" {
			n++
		}
	}
	return n
}
