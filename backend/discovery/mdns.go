package discovery

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/mdns"
)

// MDNSDiscovery handles mDNS/DNS-SD advertisement and browsing for _lantransfer._tcp.local.
type MDNSDiscovery struct {
	deviceID   string
	deviceName string
	port       int
	logger     *slog.Logger

	mu      sync.Mutex
	server  *mdns.Server
	running bool
	cancel  context.CancelFunc
}

// NewMDNSDiscovery creates a new mDNS discovery handler.
func NewMDNSDiscovery(deviceID, deviceName string, port int, logger *slog.Logger) *MDNSDiscovery {
	if logger == nil {
		logger = slog.Default()
	}
	return &MDNSDiscovery{
		deviceID:   deviceID,
		deviceName: deviceName,
		port:       port,
		logger:     logger.With("component", "discovery.mdns"),
	}
}

// SetPort updates the advertised TCP port (call before Start).
func (m *MDNSDiscovery) SetPort(port int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if port > 0 {
		m.port = port
	}
}

// SetDeviceName updates the advertised device name.
func (m *MDNSDiscovery) SetDeviceName(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name != "" {
		m.deviceName = name
	}
}

// Start begins advertising the local service on the selected interface and browsing for peers.
// Note: Discovery packets never include pairing secrets, private keys, or filenames.
func (m *MDNSDiscovery) Start(ctx context.Context, ifIndex uint32, ips []net.IP, onPeer func(PeerEndpoint)) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}

	var iface *net.Interface
	if ifIndex > 0 {
		if resolved, err := net.InterfaceByIndex(int(ifIndex)); err == nil {
			iface = resolved
		}
	}

	txt := []string{
		"device_id=" + m.deviceID,
		"device_name=" + m.deviceName,
		"protocol_version=" + strconv.Itoa(int(ProtocolVersion)),
	}

	instanceName := fmt.Sprintf("EtherShare-%s", m.deviceID)
	if len(m.deviceID) > 8 {
		instanceName = fmt.Sprintf("EtherShare-%s", m.deviceID[:8])
	}

	service, err := mdns.NewMDNSService(
		instanceName,
		ServiceName,
		ServiceDomain,
		"",
		m.port,
		ips,
		txt,
	)
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("create mDNS service: %w", err)
	}

	server, err := mdns.NewServer(&mdns.Config{
		Zone:  service,
		Iface: iface,
	})
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("start mDNS server: %w", err)
	}

	browseCtx, cancel := context.WithCancel(ctx)
	m.server = server
	m.cancel = cancel
	m.running = true
	m.mu.Unlock()

	go m.browseLoop(browseCtx, iface, ifIndex, onPeer)
	m.logger.Info("mDNS discovery started", "service", ServiceName, "port", m.port, "if_index", ifIndex)
	return nil
}

// Stop shuts down the mDNS server and browse loop.
func (m *MDNSDiscovery) Stop() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.server != nil {
		err := m.server.Shutdown()
		m.server = nil
		m.running = false
		return err
	}
	m.running = false
	return nil
}

func (m *MDNSDiscovery) browseLoop(ctx context.Context, iface *net.Interface, ifIndex uint32, onPeer func(PeerEndpoint)) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	// Run an immediate query on start
	m.queryOnce(iface, ifIndex, onPeer)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.queryOnce(iface, ifIndex, onPeer)
		}
	}
}

func (m *MDNSDiscovery) queryOnce(iface *net.Interface, ifIndex uint32, onPeer func(PeerEndpoint)) {
	entriesCh := make(chan *mdns.ServiceEntry, 16)
	done := make(chan struct{})

	go func() {
		defer close(done)
		for entry := range entriesCh {
			peer, ok := m.parseEntry(entry, ifIndex)
			if ok && onPeer != nil {
				onPeer(peer)
			}
		}
	}()

	params := mdns.DefaultParams(ServiceName)
	params.Domain = ServiceDomain
	params.Interface = iface
	params.Entries = entriesCh
	params.Timeout = 2 * time.Second
	params.DisableIPv6 = false

	if err := mdns.Query(params); err != nil {
		m.logger.Debug("mDNS query returned error", "error", err)
	}
	close(entriesCh)
	<-done
}

func (m *MDNSDiscovery) parseEntry(entry *mdns.ServiceEntry, ifIndex uint32) (PeerEndpoint, bool) {
	if entry == nil || entry.Port <= 0 || entry.Port > 65535 {
		return PeerEndpoint{}, false
	}

	var deviceID, deviceName string
	protoVer := 0
	for _, field := range entry.InfoFields {
		k, v, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		switch k {
		case "device_id":
			deviceID = strings.TrimSpace(v)
		case "device_name":
			deviceName = strings.TrimSpace(v)
		case "protocol_version":
			if pv, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				protoVer = pv
			}
		}
	}

	if deviceID == "" || deviceID == m.deviceID {
		return PeerEndpoint{}, false
	}
	if protoVer != int(ProtocolVersion) {
		return PeerEndpoint{}, false
	}
	if deviceName == "" {
		deviceName = entry.Host
	}

	var addrs []net.IP
	if entry.AddrV6 != nil {
		// Strip any zone before storing (Appendix C.1)
		ip6 := make(net.IP, len(entry.AddrV6))
		copy(ip6, entry.AddrV6)
		addrs = append(addrs, ip6)
	}
	if entry.AddrV4 != nil {
		ip4 := entry.AddrV4.To4()
		if ip4 != nil {
			addrs = append(addrs, ip4)
		}
	}
	if len(addrs) == 0 {
		return PeerEndpoint{}, false
	}

	return PeerEndpoint{
		DeviceID:        deviceID,
		DeviceName:      deviceName,
		Addresses:       addrs,
		Port:            entry.Port,
		ProtocolVersion: protoVer,
		Sources:         []string{"mdns"},
		InterfaceIndex:  ifIndex,
		LastSeen:        time.Now(),
		State:           PeerAvailable,
	}, true
}
