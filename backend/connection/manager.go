package connection

import (
	"context"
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

	mu          sync.RWMutex
	sessions    map[string]*Session // keyed by Session.ID
	onNew       []func(*Session)
	cancel      context.CancelFunc
	running     bool
}

// NewManager creates a new connection Manager.
func NewManager(logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		listener: NewListener(logger),
		dialer:   NewDialer(5*time.Second, logger),
		logger:   logger.With("component", "connection.manager"),
		sessions: make(map[string]*Session),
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
	m.mu.Lock()
	m.sessions[sess.ID] = sess
	m.mu.Unlock()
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
	for {
		conn, err := m.listener.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
				m.logger.Debug("accept error", "error", err)
				return
			}
		}

		sess := NewSession(conn, "inbound", m.logger)
		m.mu.Lock()
		m.sessions[sess.ID] = sess
		handlers := append([]func(*Session){}, m.onNew...)
		m.mu.Unlock()

		for _, h := range handlers {
			go h(sess)
		}
	}
}
