package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"sync"
	"time"

	"golang.org/x/net/ipv6"
)

// UDPFallback implements custom UDP discovery on port 45877 (Appendix C.3, C.4, C.10).
type UDPFallback struct {
	deviceIDBytes [16]byte
	deviceIDHex   string
	deviceName    string
	tcpPort       uint16
	logger        *slog.Logger

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	conns   []net.PacketConn
}

// NewUDPFallback creates a new UDP fallback discovery service.
func NewUDPFallback(deviceIDHex, deviceName string, tcpPort uint16, logger *slog.Logger) *UDPFallback {
	if logger == nil {
		logger = slog.Default()
	}
	var idBytes [16]byte
	if decoded, err := hex.DecodeString(deviceIDHex); err == nil {
		copy(idBytes[:], decoded)
	} else {
		copy(idBytes[:], []byte(deviceIDHex))
	}

	return &UDPFallback{
		deviceIDBytes: idBytes,
		deviceIDHex:   deviceIDHex,
		deviceName:    deviceName,
		tcpPort:       tcpPort,
		logger:        logger.With("component", "discovery.udp_fallback"),
	}
}

// SetTCPPort updates the advertised TCP listener port (call before Start).
func (u *UDPFallback) SetTCPPort(port uint16) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if port > 0 {
		u.tcpPort = port
	}
}

// SetDeviceName updates the advertised device name.
func (u *UDPFallback) SetDeviceName(name string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if name != "" {
		u.deviceName = name
	}
}

// Start begins sending and receiving UDP discovery beacons bound to the selected Ethernet adapter.
func (u *UDPFallback) Start(ctx context.Context, adapterIPv4, adapterIPv6 net.IP, ifIndex, ipv6IfIndex uint32, onPeer func(PeerEndpoint)) error {
	u.mu.Lock()
	if u.running {
		u.mu.Unlock()
		return nil
	}

	runCtx, cancel := context.WithCancel(ctx)
	u.cancel = cancel
	u.running = true
	u.conns = nil
	u.mu.Unlock()

	var startedAny bool

	// 1. IPv4 listener on 0.0.0.0:45877 (receive) + adapter-bound sender
	if adapterIPv4 != nil {
		if err := u.startIPv4(runCtx, adapterIPv4, ifIndex, onPeer); err != nil {
			u.logger.Warn("IPv4 UDP fallback failed to start", "error", err)
		} else {
			startedAny = true
		}
	}

	// 2. IPv6 link-local multicast ff02::1 on port 45877
	if adapterIPv6 != nil && ipv6IfIndex > 0 {
		if err := u.startIPv6(runCtx, adapterIPv6, ipv6IfIndex, onPeer); err != nil {
			u.logger.Warn("IPv6 UDP fallback failed to start", "error", err)
		} else {
			startedAny = true
		}
	}

	if !startedAny {
		cancel()
		u.mu.Lock()
		u.running = false
		u.mu.Unlock()
		return fmt.Errorf("no usable IPv4 or IPv6 link-local address for UDP fallback")
	}

	return nil
}

// Stop closes all UDP fallback sockets and stops announce loops.
func (u *UDPFallback) Stop() error {
	u.mu.Lock()
	defer u.mu.Unlock()

	if u.cancel != nil {
		u.cancel()
		u.cancel = nil
	}
	for _, c := range u.conns {
		_ = c.Close()
	}
	u.conns = nil
	u.running = false
	return nil
}

func (u *UDPFallback) startIPv4(ctx context.Context, adapterIPv4 net.IP, ifIndex uint32, onPeer func(PeerEndpoint)) error {
	lc := listenConfigForIPv4Sender(ifIndex)

	// Bind sender specifically to the selected Ethernet adapter's IPv4 address (Appendix C.10)
	senderBind := net.JoinHostPort(adapterIPv4.String(), "0")
	senderConn, err := lc.ListenPacket(ctx, "udp4", senderBind)
	if err != nil {
		return fmt.Errorf("bind IPv4 sender on %s: %w", senderBind, err)
	}

	// Receiver listens on UDP 45877; validate arrival subnet/interface
	recvConn, err := net.ListenPacket("udp4", fmt.Sprintf(":%d", FallbackPort))
	if err != nil {
		_ = senderConn.Close()
		return fmt.Errorf("listen IPv4 fallback port %d: %w", FallbackPort, err)
	}

	u.mu.Lock()
	u.conns = append(u.conns, senderConn, recvConn)
	u.mu.Unlock()

	bcastDst := &net.UDPAddr{IP: net.IPv4bcast, Port: FallbackPort}

	go u.announceLoop(ctx, senderConn, bcastDst)
	go u.receiveLoop(ctx, recvConn, ifIndex, true, onPeer)

	u.logger.Info("IPv4 UDP fallback started", "local_ip", adapterIPv4.String(), "if_index", ifIndex)
	return nil
}

func (u *UDPFallback) startIPv6(ctx context.Context, adapterIPv6 net.IP, ipv6IfIndex uint32, onPeer func(PeerEndpoint)) error {
	iface, err := net.InterfaceByIndex(int(ipv6IfIndex))
	if err != nil {
		return fmt.Errorf("lookup IPv6 interface %d: %w", ipv6IfIndex, err)
	}

	group := net.ParseIP("ff02::1")
	conn, err := net.ListenPacket("udp6", fmt.Sprintf(":%d", FallbackPort))
	if err != nil {
		return fmt.Errorf("listen IPv6 fallback port %d: %w", FallbackPort, err)
	}

	pc := ipv6.NewPacketConn(conn)
	if err := pc.JoinGroup(iface, &net.UDPAddr{IP: group}); err != nil {
		_ = conn.Close()
		return fmt.Errorf("join IPv6 multicast ff02::1 on %s: %w", iface.Name, err)
	}
	_ = pc.SetMulticastInterface(iface)
	_ = pc.SetMulticastHopLimit(1) // Link-local only

	u.mu.Lock()
	u.conns = append(u.conns, conn)
	u.mu.Unlock()

	dst := &net.UDPAddr{
		IP:   group,
		Port: FallbackPort,
		Zone: fmt.Sprintf("%d", ipv6IfIndex),
	}

	go u.announceLoop(ctx, conn, dst)
	go u.receiveLoop(ctx, conn, ipv6IfIndex, false, onPeer)

	u.logger.Info("IPv6 UDP fallback started", "local_ip", adapterIPv6.String(), "ipv6_if_index", ipv6IfIndex)
	return nil
}

func (u *UDPFallback) announceLoop(ctx context.Context, conn net.PacketConn, dst net.Addr) {
	// Immediate initial announce
	u.sendBeacon(conn, dst, BeaconAnnounce)

	for {
		jitterMs := int64(0)
		if n, err := rand.Int(rand.Reader, big.NewInt(1000)); err == nil {
			jitterMs = n.Int64() - 500 // ±500ms jitter
		}
		wait := 3*time.Second + time.Duration(jitterMs)*time.Millisecond

		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			u.sendBeacon(conn, dst, BeaconAnnounce)
		}
	}
}

func (u *UDPFallback) sendBeacon(conn net.PacketConn, dst net.Addr, msgType BeaconType) {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])

	msg := BeaconMessage{
		Magic:           BeaconMagic,
		ProtocolVersion: ProtocolVersion,
		MessageType:     msgType,
		DeviceID:        u.deviceIDBytes,
		DeviceNameLen:   uint16(len(u.deviceName)),
		DeviceName:      u.deviceName,
		TCPPort:         u.tcpPort,
		Capabilities:    1,
		Nonce:           nonce,
	}

	payload, err := EncodeBeacon(msg)
	if err != nil {
		u.logger.Warn("failed to encode discovery beacon", "error", err)
		return
	}

	if _, err := conn.WriteTo(payload, dst); err != nil {
		u.logger.Debug("failed to send discovery beacon", "dst", dst.String(), "error", err)
	}
}

func (u *UDPFallback) receiveLoop(ctx context.Context, conn net.PacketConn, ifIndex uint32, isIPv4 bool, onPeer func(PeerEndpoint)) {
	buf := make([]byte, MaxBeaconSize+64)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}

		msg, err := DecodeBeacon(buf[:n])
		if err != nil {
			continue
		}

		peerID := hex.EncodeToString(msg.DeviceID[:])
		if peerID == u.deviceIDHex {
			continue
		}

		udpAddr, ok := addr.(*net.UDPAddr)
		if !ok || udpAddr.IP == nil {
			continue
		}

		// Validate link-local origin to reject unintended Wi-Fi/routed packets (Appendix C.7/C.10)
		ip := make(net.IP, len(udpAddr.IP))
		copy(ip, udpAddr.IP)
		if isIPv4 {
			ip4 := ip.To4()
			if ip4 == nil || ip4[0] != 169 || ip4[1] != 254 {
				// Discard non-APIPA packets on IPv4 fallback
				continue
			}
			ip = ip4
		} else {
			if !ip.IsLinkLocalUnicast() {
				continue
			}
			// If UDPAddr carried a zone, ensure it matches our selected Ethernet interface
			if udpAddr.Zone != "" && udpAddr.Zone != fmt.Sprintf("%d", ifIndex) {
				continue
			}
		}

		if onPeer != nil {
			onPeer(PeerEndpoint{
				DeviceID:        peerID,
				DeviceName:      msg.DeviceName,
				Addresses:       []net.IP{ip},
				Port:            int(msg.TCPPort),
				ProtocolVersion: int(msg.ProtocolVersion),
				Capabilities:    msg.Capabilities,
				Sources:         []string{"udp_fallback"},
				InterfaceIndex:  ifIndex,
				LastSeen:        time.Now(),
				State:           PeerAvailable,
			})
		}
	}
}
