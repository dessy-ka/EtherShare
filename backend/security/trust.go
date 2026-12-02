package security

import (
	"fmt"
	"sync"
)

// TrustStore manages pinned trusted peer identities.
type TrustStore interface {
	AddTrusted(peer TrustedPeer) error
	RemoveTrusted(deviceID string) error
	GetTrusted(deviceID string) (*TrustedPeer, error)
	GetAllTrusted() ([]TrustedPeer, error)
	IsTrusted(fingerprint string) bool
}

// InMemoryTrustStore provides an in-memory TrustStore implementation.
type InMemoryTrustStore struct {
	mu    sync.RWMutex
	peers map[string]TrustedPeer
}

// NewInMemoryTrustStore creates an empty InMemoryTrustStore.
func NewInMemoryTrustStore() *InMemoryTrustStore {
	return &InMemoryTrustStore{
		peers: make(map[string]TrustedPeer),
	}
}

func (s *InMemoryTrustStore) AddTrusted(peer TrustedPeer) error {
	if peer.DeviceID == "" || peer.Fingerprint == "" {
		return fmt.Errorf("device_id and fingerprint are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peers[peer.DeviceID] = peer
	return nil
}

func (s *InMemoryTrustStore) RemoveTrusted(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.peers, deviceID)
	return nil
}

func (s *InMemoryTrustStore) GetTrusted(deviceID string) (*TrustedPeer, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.peers[deviceID]
	if !ok {
		return nil, fmt.Errorf("trusted peer %s not found", deviceID)
	}
	return &p, nil
}

func (s *InMemoryTrustStore) GetAllTrusted() ([]TrustedPeer, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TrustedPeer, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, p)
	}
	return out, nil
}

func (s *InMemoryTrustStore) IsTrusted(fingerprint string) bool {
	if fingerprint == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.peers {
		if p.Fingerprint == fingerprint {
			return true
		}
	}
	return false
}
