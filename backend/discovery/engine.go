package discovery

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"time"
)

// Engine coordinates mDNS/DNS-SD discovery, UDP fallback discovery, and the PeerRegistry.
type Engine struct {
	mdns     *MDNSDiscovery
	udp      *UDPFallback
	registry *PeerRegistry
	logger   *slog.Logger

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	status  DiscoveryStatus
}

// NewEngine creates a new discovery Engine.
func NewEngine(deviceID, deviceName string, tcpPort int, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		mdns:     NewMDNSDiscovery(deviceID, deviceName, tcpPort, logger),
		udp:      NewUDPFallback(deviceID, deviceName, uint16(tcpPort), logger),
		registry: NewPeerRegistry(logger),
		logger:   logger.With("component", "discovery.engine"),
	}
}

// SetTCPPort updates the advertised TCP listener port for mDNS and UDP fallback.
func (e *Engine) SetTCPPort(port int) {
	if port <= 0 {
		return
	}
	e.mdns.SetPort(port)
	e.udp.SetTCPPort(uint16(port))
}

// SetDeviceName updates the advertised display name for mDNS and UDP fallback.
func (e *Engine) SetDeviceName(name string) {
	if name == "" {
		return
	}
	e.mdns.SetDeviceName(name)
	e.udp.SetDeviceName(name)
}

// Start launches mDNS (primary) and UDP fallback discovery on the selected Ethernet adapter.
func (e *Engine) Start(ctx context.Context, adapterIPv4, adapterIPv6 net.IP, ifIndex, ipv6IfIndex uint32) error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.cancel = cancel
	e.running = true
	e.status = DiscoveryStatus{}
	e.mu.Unlock()

	var ips []net.IP
	if adapterIPv6 != nil {
		ips = append(ips, adapterIPv6)
	}
	if adapterIPv4 != nil {
		ips = append(ips, adapterIPv4)
	}

	onPeer := func(p PeerEndpoint) {
		e.registry.Upsert(p)
	}

	// Start mDNS; if it fails (e.g. Windows port 5353 conflict), record controlled fallback reason.
	if err := e.mdns.Start(runCtx, ifIndex, ips, onPeer); err != nil {
		e.logger.Warn("mDNS unavailable, continuing with UDP fallback", "error", err)
		e.mu.Lock()
		e.status.MDNSActive = false
		e.status.MDNSError = err.Error()
		e.mu.Unlock()
	} else {
		e.mu.Lock()
		e.status.MDNSActive = true
		e.mu.Unlock()
	}

	if err := e.udp.Start(runCtx, adapterIPv4, adapterIPv6, ifIndex, ipv6IfIndex, onPeer); err != nil {
		e.logger.Warn("UDP fallback unavailable", "error", err)
		e.mu.Lock()
		e.status.UDPFallbackActive = false
		e.status.UDPFallbackError = err.Error()
		e.mu.Unlock()
	} else {
		e.mu.Lock()
		e.status.UDPFallbackActive = true
		e.mu.Unlock()
	}

	// Background stale-peer expiry
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				e.registry.ExpireStale(30 * time.Second)
			}
		}
	}()

	return nil
}

// Stop shuts down mDNS and UDP discovery.
func (e *Engine) Stop() error {
	e.mu.Lock()
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.running = false
	e.status.MDNSActive = false
	e.status.UDPFallbackActive = false
	e.mu.Unlock()

	_ = e.mdns.Stop()
	_ = e.udp.Stop()
	return nil
}

// GetPeers returns all currently discovered peers.
func (e *Engine) GetPeers() []PeerEndpoint {
	return e.registry.GetAll()
}

// GetRegistry exposes the underlying PeerRegistry.
func (e *Engine) GetRegistry() *PeerRegistry {
	return e.registry
}

// GetStatus returns discovery health details for diagnostics.
func (e *Engine) GetStatus() DiscoveryStatus {
	e.mu.Lock()
	s := e.status
	e.mu.Unlock()
	s.PeerCount = len(e.registry.GetAll())
	return s
}

// OnPeerEvent registers a listener for peer changes.
func (e *Engine) OnPeerEvent(handler func(event string, peer PeerEndpoint)) {
	e.registry.OnPeerChanged(handler)
}
