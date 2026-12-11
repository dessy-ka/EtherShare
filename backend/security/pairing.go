package security

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"sync"
	"time"

	"ethershare/backend/protocol"
	"github.com/jtejido/spake2plus"
)

const (
	DefaultPairingTimeout = 120 * time.Second
	MaxFailedAttempts     = 3
)

var (
	ErrPairingExpired   = errors.New("pairing code has expired")
	ErrPairingRateLimit = errors.New("too many failed pairing attempts; please wait")
	ErrPairingFailed    = errors.New("pairing verification failed")
	ErrNoActiveCode     = errors.New("no active pairing code")
)

var pairingSalt = []byte("ethershare-spake2plus-v2")

// boundPassword ties the pairing code to one TLS connection, so a device relaying the
// exchange between two connections cannot make the confirmations match.
func boundPassword(code string, channelBinding []byte) ([]byte, error) {
	if len(channelBinding) == 0 {
		return nil, errors.New("pairing requires a TLS channel binding")
	}
	return append([]byte(code), channelBinding...), nil
}

// PairingResult contains the outcome of a SPAKE2+ pairing exchange.
type PairingResult struct {
	PeerID          string `json:"peer_id"`
	PeerName        string `json:"peer_name"`
	PeerFingerprint string `json:"peer_fingerprint"`
	SharedSecret    []byte `json:"-"`
	Success         bool   `json:"success"`
}

// RateLimiter tracks failed pairing attempts per peer/address with exponential cooldown.
type RateLimiter struct {
	mu       sync.Mutex
	attempts map[string]*attemptState
}

type attemptState struct {
	failures     int
	blockedUntil time.Time
}

// NewRateLimiter creates a RateLimiter for pairing attempts.
func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		attempts: make(map[string]*attemptState),
	}
}

// Check returns an error if key is currently in a cooldown window.
func (r *RateLimiter) Check(key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.attempts[key]
	if !ok {
		return nil
	}
	if time.Now().Before(st.blockedUntil) {
		rem := time.Until(st.blockedUntil).Round(time.Second)
		return fmt.Errorf("%w (%s remaining)", ErrPairingRateLimit, rem)
	}
	return nil
}

// RecordFailure increments failure count and applies cooldown after MaxFailedAttempts.
func (r *RateLimiter) RecordFailure(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.attempts[key]
	if !ok {
		st = &attemptState{}
		r.attempts[key] = st
	}
	st.failures++
	if st.failures >= MaxFailedAttempts {
		shift := st.failures - MaxFailedAttempts
		if shift > 3 {
			shift = 3
		}
		cooldown := 30 * time.Second * time.Duration(1<<shift) // 30s, 60s, 120s, 240s
		st.blockedUntil = time.Now().Add(cooldown)
	}
}

// Reset clears failure state on successful pairing.
func (r *RateLimiter) Reset(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.attempts, key)
}

// PairingService manages short-lived 8-digit pairing codes and SPAKE2+ handshakes.
type PairingService struct {
	identity *DeviceIdentity
	limiter  *RateLimiter
	logger   *slog.Logger

	mu         sync.Mutex
	activeCode string
	expiresAt  time.Time
	guesses    int // attempts answered for activeCode, from any address
}

// NewPairingService creates a new PairingService.
func NewPairingService(identity *DeviceIdentity, logger *slog.Logger) *PairingService {
	if logger == nil {
		logger = slog.Default()
	}
	return &PairingService{
		identity: identity,
		limiter:  NewRateLimiter(),
		logger:   logger.With("component", "security.pairing"),
	}
}

// GenerateCode generates a cryptographically random 8-digit pairing code valid for 2 minutes.
// The code is never logged or included in discovery advertisements.
func (p *PairingService) GenerateCode(timeout time.Duration) (string, time.Time, error) {
	if timeout <= 0 {
		timeout = DefaultPairingTimeout
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100000000))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("generate pairing code: %w", err)
	}
	code := fmt.Sprintf("%08d", n.Int64())
	exp := time.Now().Add(timeout)

	p.mu.Lock()
	p.activeCode = code
	p.expiresAt = exp
	p.guesses = 0
	p.mu.Unlock()

	p.logger.Info("generated new pairing session", "expires_at", exp.Format(time.RFC3339))
	return code, exp, nil
}

// ClearCode invalidates any active pairing code.
func (p *PairingService) ClearCode() {
	p.mu.Lock()
	p.activeCode = ""
	p.expiresAt = time.Time{}
	p.mu.Unlock()
}

type spakeWirePayload struct {
	Element      []byte `json:"element,omitempty"`
	Confirmation []byte `json:"confirmation,omitempty"`
}

// InitiatePairing runs the client/initiator side of SPAKE2+ over rw using the user-entered 8-digit code.
func (p *PairingService) InitiatePairing(rw io.ReadWriter, remoteKey string, peerID, code string, channelBinding []byte) (*PairingResult, error) {
	if err := p.limiter.Check(remoteKey); err != nil {
		return nil, err
	}

	password, err := boundPassword(code, channelBinding)
	if err != nil {
		return nil, err
	}

	s := spake2plus.P256Sha256HkdfHmac(spake2plus.Argon2(1, 32*1024, 1))
	client, err := spake2plus.NewClient(
		s,
		[]byte(p.identity.DeviceID),
		[]byte(peerID),
		password,
		pairingSalt,
	)
	if err != nil {
		return nil, fmt.Errorf("init SPAKE2+ client: %w", err)
	}

	ephemA, err := client.EphemeralPublic()
	if err != nil {
		return nil, fmt.Errorf("generate ephemeral public: %w", err)
	}

	step1Bytes, _ := json.Marshal(spakeWirePayload{Element: ephemA})
	reqFrame, err := protocol.NewJSONFrame(protocol.MsgPairRequest, "", protocol.PairMessage{
		Step:        1,
		Payload:     step1Bytes,
		DeviceID:    p.identity.DeviceID,
		DeviceName:  p.identity.DisplayName,
		Fingerprint: p.identity.Fingerprint,
	})
	if err != nil {
		return nil, err
	}
	if err := protocol.WriteFrame(rw, reqFrame); err != nil {
		return nil, err
	}

	// Wait for responder's B + confirmation
	respFrame, err := protocol.ReadFrame(rw)
	if err != nil {
		return nil, err
	}
	if respFrame.MsgType != protocol.MsgPairResponse {
		return nil, ErrPairingFailed
	}
	var respMsg protocol.PairMessage
	if err := json.Unmarshal(respFrame.Payload, &respMsg); err != nil {
		return nil, ErrPairingFailed
	}
	if respMsg.ErrorMessage != "" {
		p.limiter.RecordFailure(remoteKey)
		return nil, fmt.Errorf("%w: %s", ErrPairingFailed, respMsg.ErrorMessage)
	}

	var respWire spakeWirePayload
	if err := json.Unmarshal(respMsg.Payload, &respWire); err != nil {
		return nil, ErrPairingFailed
	}

	shared, err := client.CompleteHandshake(&spake2plus.ServerMaterial{B: respWire.Element})
	if err != nil {
		p.limiter.RecordFailure(remoteKey)
		return nil, ErrPairingFailed
	}
	if err := shared.Verify(respWire.Confirmation); err != nil {
		p.limiter.RecordFailure(remoteKey)
		return nil, ErrPairingFailed
	}

	// Send client confirmation
	step2Bytes, _ := json.Marshal(spakeWirePayload{Confirmation: shared.Confirmation()})
	confirmFrame, err := protocol.NewJSONFrame(protocol.MsgPairRequest, "", protocol.PairMessage{
		Step:        2,
		Payload:     step2Bytes,
		DeviceID:    p.identity.DeviceID,
		DeviceName:  p.identity.DisplayName,
		Fingerprint: p.identity.Fingerprint,
	})
	if err != nil {
		return nil, err
	}
	if err := protocol.WriteFrame(rw, confirmFrame); err != nil {
		return nil, err
	}

	p.limiter.Reset(remoteKey)
	return &PairingResult{
		PeerID:          respMsg.DeviceID,
		PeerName:        respMsg.DeviceName,
		PeerFingerprint: respMsg.Fingerprint,
		SharedSecret:    shared.Bytes(),
		Success:         true,
	}, nil
}

// AcceptPairing runs the server/responder side of SPAKE2+ against the currently active pairing code.
func (p *PairingService) AcceptPairing(rw io.ReadWriter, remoteKey string, initialFrame *protocol.Frame, channelBinding []byte) (*PairingResult, error) {
	if err := p.limiter.Check(remoteKey); err != nil {
		return nil, err
	}

	p.mu.Lock()
	code := p.activeCode
	exp := p.expiresAt
	p.mu.Unlock()

	if code == "" {
		return nil, ErrNoActiveCode
	}
	if time.Now().After(exp) {
		p.ClearCode()
		return nil, ErrPairingExpired
	}

	var reqMsg protocol.PairMessage
	if err := json.Unmarshal(initialFrame.Payload, &reqMsg); err != nil {
		return nil, ErrPairingFailed
	}
	var reqWire spakeWirePayload
	if err := json.Unmarshal(reqMsg.Payload, &reqWire); err != nil {
		return nil, ErrPairingFailed
	}

	password, err := boundPassword(code, channelBinding)
	if err != nil {
		return nil, err
	}

	s := spake2plus.P256Sha256HkdfHmac(spake2plus.Argon2(1, 32*1024, 1))
	tmpClient, err := spake2plus.NewClient(
		s,
		[]byte(reqMsg.DeviceID),
		[]byte(p.identity.DeviceID),
		password,
		pairingSalt,
	)
	if err != nil {
		return nil, err
	}
	verifier, err := tmpClient.Verifier()
	if err != nil {
		return nil, err
	}

	lookup := spake2plus.NewMapLookup()
	_ = lookup.Add([]byte(reqMsg.DeviceID), verifier)

	server, err := spake2plus.NewServer(s, lookup, []byte(p.identity.DeviceID))
	if err != nil {
		return nil, err
	}

	mat, shared, err := server.Handshake([]byte(reqMsg.DeviceID), reqWire.Element)
	if err != nil {
		p.limiter.RecordFailure(remoteKey)
		return nil, ErrPairingFailed
	}

	respWireBytes, _ := json.Marshal(spakeWirePayload{
		Element:      mat.B,
		Confirmation: shared.Confirmation(),
	})
	respFrame, err := protocol.NewJSONFrame(protocol.MsgPairResponse, "", protocol.PairMessage{
		Step:        1,
		Payload:     respWireBytes,
		DeviceID:    p.identity.DeviceID,
		DeviceName:  p.identity.DisplayName,
		Fingerprint: p.identity.Fingerprint,
	})
	if err != nil {
		return nil, err
	}
	// The reply lets the other side test its guess, so count it now: a client with a wrong
	// code simply disconnects. The per-code limit also covers attackers changing address.
	p.mu.Lock()
	if p.activeCode != code || p.guesses >= MaxFailedAttempts {
		p.mu.Unlock()
		return nil, ErrNoActiveCode
	}
	p.guesses++
	p.mu.Unlock()
	p.limiter.RecordFailure(remoteKey) // undone by Reset on success

	if err := protocol.WriteFrame(rw, respFrame); err != nil {
		return nil, err
	}

	// Read client confirmation
	confirmFrame, err := protocol.ReadFrame(rw)
	if err != nil {
		return nil, err
	}
	var confirmMsg protocol.PairMessage
	if err := json.Unmarshal(confirmFrame.Payload, &confirmMsg); err != nil {
		return nil, ErrPairingFailed
	}
	var confirmWire spakeWirePayload
	if err := json.Unmarshal(confirmMsg.Payload, &confirmWire); err != nil {
		return nil, ErrPairingFailed
	}

	if err := shared.Verify(confirmWire.Confirmation); err != nil {
		return nil, ErrPairingFailed
	}

	p.limiter.Reset(remoteKey)
	p.ClearCode()
	return &PairingResult{
		PeerID:          reqMsg.DeviceID,
		PeerName:        reqMsg.DeviceName,
		PeerFingerprint: reqMsg.Fingerprint,
		SharedSecret:    shared.Bytes(),
		Success:         true,
	}, nil
}
