package discovery

import (
	"log/slog"
	"net"
	"sync"
	"time"
)

// PeerRegistry maintains a deduplicated list of discovered peers across mDNS and UDP fallback.
type PeerRegistry struct {
	logger *slog.Logger

	mu       sync.RWMutex
	peers    map[string]PeerEndpoint
	handlers []func(event string, peer PeerEndpoint)
}

// NewPeerRegistry creates a new thread-safe PeerRegistry.
func NewPeerRegistry(logger *slog.Logger) *PeerRegistry {
	if logger == nil {
		logger = slog.Default()
	}
	return &PeerRegistry{
		logger: logger.With("component", "discovery.registry"),
		peers:  make(map[string]PeerEndpoint),
	}
}

// Upsert inserts or updates a peer, deduplicating by DeviceID and merging addresses/sources.
func (r *PeerRegistry) Upsert(peer PeerEndpoint) {
	if peer.DeviceID == "" {
		return
	}

	r.mu.Lock()
	existing, found := r.peers[peer.DeviceID]
	event := "added"
	if found {
		event = "updated"
		peer.Addresses = mergeIPs(existing.Addresses, peer.Addresses)
		peer.Sources = mergeStrings(existing.Sources, peer.Sources)
		peer.Trusted = existing.Trusted
		if existing.State == PeerConnected {
			peer.State = PeerConnected
		}
	}
	if peer.LastSeen.IsZero() {
		peer.LastSeen = time.Now()
	}
	r.peers[peer.DeviceID] = peer
	handlers := append([]func(string, PeerEndpoint){}, r.handlers...)
	r.mu.Unlock()

	for _, h := range handlers {
		h(event, peer)
	}
}

// Remove deletes a peer by DeviceID.
func (r *PeerRegistry) Remove(deviceID string) {
	r.mu.Lock()
	peer, ok := r.peers[deviceID]
	if ok {
		delete(r.peers, deviceID)
	}
	handlers := append([]func(string, PeerEndpoint){}, r.handlers...)
	r.mu.Unlock()

	if ok {
		peer.State = PeerOffline
		for _, h := range handlers {
			h("removed", peer)
		}
	}
}

// Get returns a copy of a peer by DeviceID.
func (r *PeerRegistry) Get(deviceID string) (*PeerEndpoint, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.peers[deviceID]
	if !ok {
		return nil, false
	}
	return &p, true
}

// GetAll returns all currently known peers.
func (r *PeerRegistry) GetAll() []PeerEndpoint {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PeerEndpoint, 0, len(r.peers))
	for _, p := range r.peers {
		out = append(out, p)
	}
	return out
}

// ExpireStale removes peers that haven't been seen within timeout.
func (r *PeerRegistry) ExpireStale(timeout time.Duration) []PeerEndpoint {
	now := time.Now()
	var expired []PeerEndpoint

	r.mu.Lock()
	for id, p := range r.peers {
		if now.Sub(p.LastSeen) > timeout {
			p.State = PeerOffline
			expired = append(expired, p)
			delete(r.peers, id)
		}
	}
	handlers := append([]func(string, PeerEndpoint){}, r.handlers...)
	r.mu.Unlock()

	for _, p := range expired {
		for _, h := range handlers {
			h("removed", p)
		}
	}
	return expired
}

// SetPeerState updates the state (e.g. connecting, connected, available) for a known peer.
func (r *PeerRegistry) SetPeerState(deviceID string, state PeerState) {
	r.mu.Lock()
	p, ok := r.peers[deviceID]
	if !ok {
		r.mu.Unlock()
		return
	}
	p.State = state
	r.peers[deviceID] = p
	handlers := append([]func(string, PeerEndpoint){}, r.handlers...)
	r.mu.Unlock()

	for _, h := range handlers {
		h("updated", p)
	}
}

// OnPeerChanged registers a callback for peer additions, updates, and removals.
func (r *PeerRegistry) OnPeerChanged(handler func(event string, peer PeerEndpoint)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers = append(r.handlers, handler)
}

// mergeIPs returns incoming addresses first (most recently announced), followed by
// previously known ones not re-announced, so a changed address is tried first.
// maxPeerAddresses bounds how many addresses are remembered per peer; the oldest (last)
// are dropped first, so addresses from long-ago networks fall away on their own.
const maxPeerAddresses = 8

func mergeIPs(existing, incoming []net.IP) []net.IP {
	out := make([]net.IP, 0, len(existing)+len(incoming))
	seen := make(map[string]struct{})
	for _, list := range [][]net.IP{incoming, existing} {
		for _, ip := range list {
			if ip == nil {
				continue
			}
			k := ip.String()
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				if len(out) < maxPeerAddresses {
					out = append(out, ip)
				}
			}
		}
	}
	return out
}

func mergeStrings(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := make(map[string]struct{})
	for _, s := range a {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range b {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}
