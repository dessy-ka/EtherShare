package security

import (
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ethershare/backend/protocol"
)

const identityKeyName = "device_identity_priv"

// Manager coordinates device identity, SPAKE2+ pairing, TLS 1.3, and trusted peers.
type Manager struct {
	dataDir    string
	keyStore   KeyStore
	trustStore TrustStore
	pairing    *PairingService
	logger     *slog.Logger

	mu       sync.RWMutex
	identity *DeviceIdentity
}

// NewManager loads or creates the device identity and initializes security services.
func NewManager(dataDir, displayName string, keyStore KeyStore, trustStore TrustStore, logger *slog.Logger) (*Manager, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create security data dir: %w", err)
	}
	if keyStore == nil {
		var err error
		keyStore, err = NewFileKeyStore(filepath.Join(dataDir, "keys"))
		if err != nil {
			return nil, err
		}
	}
	if trustStore == nil {
		trustStore = NewInMemoryTrustStore()
	}

	m := &Manager{
		dataDir:    dataDir,
		keyStore:   keyStore,
		trustStore: trustStore,
		logger:     logger.With("component", "security.manager"),
	}

	id, err := m.loadOrCreateIdentity(displayName)
	if err != nil {
		return nil, err
	}
	m.identity = id
	m.pairing = NewPairingService(id, logger)

	return m, nil
}

func (m *Manager) loadOrCreateIdentity(displayName string) (*DeviceIdentity, error) {
	metaPath := filepath.Join(m.dataDir, "identity.json")
	if m.keyStore.Exists(identityKeyName) {
		if metaBytes, err := os.ReadFile(metaPath); err == nil {
			var id DeviceIdentity
			if err := json.Unmarshal(metaBytes, &id); err == nil {
				if privBytes, err := m.keyStore.LoadPrivateKey(identityKeyName); err == nil && len(privBytes) == ed25519.PrivateKeySize {
					id.PrivateKey = ed25519.PrivateKey(privBytes)
					if displayName != "" {
						id.DisplayName = displayName
					}
					return &id, nil
				}
			}
		}
	}

	if displayName == "" {
		if host, err := os.Hostname(); err == nil && host != "" {
			displayName = host
		} else {
			displayName = "EtherShare-PC"
		}
	}

	id, err := GenerateIdentity(displayName)
	if err != nil {
		return nil, err
	}
	if err := m.keyStore.SavePrivateKey(identityKeyName, id.PrivateKey); err != nil {
		return nil, fmt.Errorf("save private key: %w", err)
	}
	pubJSON, err := id.MarshalPublicJSON()
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(metaPath, pubJSON, 0o600); err != nil {
		return nil, fmt.Errorf("save identity metadata: %w", err)
	}
	m.logger.Info("created new device identity", "device_id", id.DeviceID, "fingerprint", id.Fingerprint)
	return id, nil
}

// GetIdentity returns a copy of the local DeviceIdentity (excluding PrivateKey).
func (m *Manager) GetIdentity() DeviceIdentity {
	m.mu.RLock()
	defer m.mu.RUnlock()
	id := *m.identity
	id.PrivateKey = nil
	return id
}

// UpdateDisplayName updates the local device display name.
func (m *Manager) UpdateDisplayName(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.identity.DisplayName = name
}

// GetTLSConfig builds a TLS 1.3 configuration.
func (m *Manager) GetTLSConfig(requireTrusted bool) (*tls.Config, error) {
	m.mu.RLock()
	id := m.identity
	m.mu.RUnlock()

	trusted, _ := m.trustStore.GetAllTrusted()
	return NewTLSConfig(id, requireTrusted, trusted)
}

// GetTLSConfigForPeer builds a TLS 1.3 configuration pinned to a specific trusted peer DeviceID.
func (m *Manager) GetTLSConfigForPeer(expectedDeviceID string) (*tls.Config, error) {
	m.mu.RLock()
	id := m.identity
	m.mu.RUnlock()

	trusted, _ := m.trustStore.GetAllTrusted()
	cfg, err := NewTLSConfig(id, true, trusted)
	if err != nil {
		return nil, err
	}
	cfg.VerifyPeerCertificate = VerifyPeerCertificateForID(trusted, expectedDeviceID)
	return cfg, nil
}

// GeneratePairingCode creates an 8-digit pairing code with the given timeout.
func (m *Manager) GeneratePairingCode(timeout time.Duration) (string, time.Time, error) {
	return m.pairing.GenerateCode(timeout)
}

// ClearPairingCode invalidates any active pairing code immediately.
func (m *Manager) ClearPairingCode() {
	m.pairing.ClearCode()
}

// ErrPairingIdentityMismatch means the fingerprint claimed during pairing is not the
// one in the peer's TLS certificate; nothing is pinned in that case.
var ErrPairingIdentityMismatch = errors.New("pairing identity does not match TLS certificate")

// InitiatePairing performs SPAKE2+ as the initiator and pins the peer on success.
func (m *Manager) InitiatePairing(rw io.ReadWriter, remoteKey, peerID, code string, channelBinding []byte, tlsFingerprint string) (*PairingResult, error) {
	res, err := m.pairing.InitiatePairing(rw, remoteKey, peerID, code, channelBinding)
	if err != nil {
		return nil, err
	}
	if res.PeerFingerprint != tlsFingerprint {
		return nil, ErrPairingIdentityMismatch
	}
	_ = m.AddTrustedPeer(TrustedPeer{
		DeviceID:    res.PeerID,
		DeviceName:  res.PeerName,
		Fingerprint: res.PeerFingerprint,
		TrustedAt:   time.Now().UTC(),
	})
	return res, nil
}

// AcceptPairing performs SPAKE2+ as the responder and pins the peer on success.
func (m *Manager) AcceptPairing(rw io.ReadWriter, remoteKey string, initialFrame *protocol.Frame, channelBinding []byte, tlsFingerprint string) (*PairingResult, error) {
	res, err := m.pairing.AcceptPairing(rw, remoteKey, initialFrame, channelBinding)
	if err != nil {
		return nil, err
	}
	if res.PeerFingerprint != tlsFingerprint {
		return nil, ErrPairingIdentityMismatch
	}
	_ = m.AddTrustedPeer(TrustedPeer{
		DeviceID:    res.PeerID,
		DeviceName:  res.PeerName,
		Fingerprint: res.PeerFingerprint,
		TrustedAt:   time.Now().UTC(),
	})
	return res, nil
}

func (m *Manager) IsTrusted(fingerprint string) bool {
	return m.trustStore.IsTrusted(fingerprint)
}

func (m *Manager) AddTrustedPeer(peer TrustedPeer) error {
	return m.trustStore.AddTrusted(peer)
}

func (m *Manager) RevokeTrust(deviceID string) error {
	return m.trustStore.RemoveTrusted(deviceID)
}

func (m *Manager) GetTrustedPeers() ([]TrustedPeer, error) {
	return m.trustStore.GetAllTrusted()
}
