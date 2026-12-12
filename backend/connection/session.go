package connection

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"ethershare/backend/protocol"
	"github.com/google/uuid"
)

// SessionState tracks the lifecycle of a peer connection.
type SessionState string

const (
	SessionNew           SessionState = "new"
	SessionHandshaking   SessionState = "handshaking"
	SessionAuthenticated SessionState = "authenticated"
	SessionActive        SessionState = "active"
	SessionClosing       SessionState = "closing"
	SessionClosed        SessionState = "closed"
)

// Session represents an active TCP/TLS connection with a remote peer.
type Session struct {
	ID           string
	PeerID       string
	PeerName     string
	Direction    string // "inbound" or "outbound"
	CreatedAt    time.Time
	LastActivity time.Time
	State        SessionState

	conn    net.Conn
	tlsConn *tls.Conn
	logger  *slog.Logger

	mu      sync.Mutex
	writeMu sync.Mutex
	readMu  sync.Mutex
	onClose func()
}

// NewSession wraps an accepted or dialed net.Conn as a Session.
func NewSession(conn net.Conn, direction string, logger *slog.Logger) *Session {
	if logger == nil {
		logger = slog.Default()
	}
	now := time.Now()
	return &Session{
		ID:           uuid.NewString(),
		Direction:    direction,
		CreatedAt:    now,
		LastActivity: now,
		State:        SessionNew,
		conn:         conn,
		logger:       logger.With("component", "connection.session"),
	}
}

// UpgradeToTLS upgrades the underlying connection to TLS 1.3 (server or client role).
func (s *Session) UpgradeToTLS(ctx context.Context, config *tls.Config, isServer bool) error {
	s.mu.Lock()
	s.State = SessionHandshaking
	raw := s.conn
	s.mu.Unlock()

	var tc *tls.Conn
	if isServer {
		tc = tls.Server(raw, config)
	} else {
		tc = tls.Client(raw, config)
	}

	if err := tc.HandshakeContext(ctx); err != nil {
		return err
	}

	s.mu.Lock()
	s.tlsConn = tc
	s.conn = tc
	s.State = SessionAuthenticated
	s.LastActivity = time.Now()
	s.mu.Unlock()
	return nil
}

// Conn returns the active connection (TLS if upgraded, otherwise raw TCP).
func (s *Session) Conn() net.Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

// PeerCertFingerprint returns the SHA-256 hex fingerprint of the peer's TLS Ed25519 certificate.
func (s *Session) PeerCertFingerprint() (string, error) {
	s.mu.Lock()
	tc := s.tlsConn
	s.mu.Unlock()
	if tc == nil {
		return "", fmt.Errorf("session is not upgraded to TLS")
	}
	certs := tc.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", fmt.Errorf("peer presented no TLS certificate")
	}
	pub, ok := certs[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", fmt.Errorf("peer certificate does not use Ed25519 public key")
	}
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:]), nil
}

// ChannelBinding returns a value unique to this TLS connection that both ends can derive (RFC 9266 style).
// Pairing mixes it into the password so the exchange cannot be relayed across two connections.
func (s *Session) ChannelBinding() ([]byte, error) {
	s.mu.Lock()
	tc := s.tlsConn
	s.mu.Unlock()
	if tc == nil {
		return nil, fmt.Errorf("session is not upgraded to TLS")
	}
	state := tc.ConnectionState()
	return state.ExportKeyingMaterial("EXPORTER-ethershare-pairing", nil, 32)
}

type idleTimeoutReader struct {
	conn    net.Conn
	timeout time.Duration
}

func (r idleTimeoutReader) Read(p []byte) (int, error) {
	if err := r.conn.SetReadDeadline(time.Now().Add(r.timeout)); err != nil {
		return 0, err
	}
	return r.conn.Read(p)
}

// IdleTimeoutReader reads from conn, failing only when no data arrives for timeout.
// Unlike a deadline on the whole transfer, it does not limit how long a busy stream may run.
func IdleTimeoutReader(conn net.Conn, timeout time.Duration) io.Reader {
	return idleTimeoutReader{conn: conn, timeout: timeout}
}

// Send writes a protocol Frame safely to the session.
func (s *Session) Send(frame *protocol.Frame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	c := s.Conn()
	if err := protocol.WriteFrame(c, frame); err != nil {
		return err
	}
	s.UpdateActivity()
	return nil
}

// Receive reads the next protocol Frame from the session.
func (s *Session) Receive() (*protocol.Frame, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()

	c := s.Conn()
	frame, err := protocol.ReadFrame(c)
	if err != nil {
		return nil, err
	}
	s.UpdateActivity()
	return frame, nil
}

// UpdateActivity refreshes the LastActivity timestamp.
func (s *Session) UpdateActivity() {
	s.mu.Lock()
	s.LastActivity = time.Now()
	s.mu.Unlock()
}

// IsAlive reports whether the session has not been closed.
func (s *Session) IsAlive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.State != SessionClosing && s.State != SessionClosed
}

// SetPeerIdentity records the authenticated peer ID and name on the session.
func (s *Session) SetPeerIdentity(peerID, peerName string) {
	s.mu.Lock()
	s.PeerID = peerID
	s.PeerName = peerName
	s.State = SessionActive
	s.mu.Unlock()
}

// Close closes the underlying connection.
func (s *Session) Close() error {
	s.mu.Lock()
	if s.State == SessionClosed {
		s.mu.Unlock()
		return nil
	}
	s.State = SessionClosed
	c := s.conn
	onClose := s.onClose
	s.onClose = nil
	s.mu.Unlock()

	if onClose != nil {
		onClose()
	}
	if c != nil {
		return c.Close()
	}
	return nil
}

// SetOnClose registers a function called once when the session is closed.
func (s *Session) SetOnClose(fn func()) {
	s.mu.Lock()
	s.onClose = fn
	s.mu.Unlock()
}

// StartHeartbeat periodically sends PING frames to monitor connection health.
func (s *Session) StartHeartbeat(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.IsAlive() {
					return
				}
				frame, err := protocol.NewJSONFrame(protocol.MsgPing, "", protocol.PingPongMessage{
					Timestamp: time.Now().UnixNano(),
				})
				if err != nil {
					continue
				}
				if err := s.Send(frame); err != nil {
					s.logger.Debug("heartbeat ping failed", "session_id", s.ID, "error", err)
					return
				}
			}
		}
	}()
}
