package connection

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"time"
)

// Dialer establishes outbound TCP and TLS 1.3 connections to peers over the selected Ethernet link.
type Dialer struct {
	timeout time.Duration
	logger  *slog.Logger
}

// NewDialer creates a new Dialer with the given connection timeout.
func NewDialer(timeout time.Duration, logger *slog.Logger) *Dialer {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Dialer{
		timeout: timeout,
		logger:  logger.With("component", "connection.dialer"),
	}
}

// BuildEndpoint constructs the dial network ("tcp6" or "tcp4") and endpoint string.
// For IPv6 link-local addresses, localIPv6IfIndex is used as the zone identifier (Appendix C.1).
func BuildEndpoint(peerIP net.IP, port int, localIPv6IfIndex uint32) (network string, endpoint string, err error) {
	if peerIP == nil {
		return "", "", fmt.Errorf("peer IP is nil")
	}
	if port <= 0 || port > 65535 {
		return "", "", fmt.Errorf("invalid peer port %d", port)
	}

	if ip4 := peerIP.To4(); ip4 != nil {
		return "tcp4", net.JoinHostPort(ip4.String(), strconv.Itoa(port)), nil
	}

	host := peerIP.String()
	if peerIP.IsLinkLocalUnicast() {
		if localIPv6IfIndex == 0 {
			return "", "", fmt.Errorf("IPv6 link-local peer requires local IPv6 interface index")
		}
		host = host + "%" + strconv.Itoa(int(localIPv6IfIndex))
	}
	return "tcp6", net.JoinHostPort(host, strconv.Itoa(port)), nil
}

// Dial opens a TCP connection to peerIP:port, applying localIPv6IfIndex for link-local IPv6.
func (d *Dialer) Dial(ctx context.Context, peerIP net.IP, port int, localIPv6IfIndex uint32) (net.Conn, error) {
	networkType, endpoint, err := BuildEndpoint(peerIP, port, localIPv6IfIndex)
	if err != nil {
		return nil, err
	}

	nd := net.Dialer{Timeout: d.timeout}
	d.logger.Debug("dialing peer", "network", networkType, "endpoint", endpoint)
	conn, err := nd.DialContext(ctx, networkType, endpoint)
	if err != nil {
		return nil, fmt.Errorf("dial %s (%s): %w", endpoint, networkType, err)
	}
	return conn, nil
}

// DialWithTLS opens a TCP connection and immediately performs a TLS 1.3 handshake.
func (d *Dialer) DialWithTLS(ctx context.Context, peerIP net.IP, port int, localIPv6IfIndex uint32, tlsConfig *tls.Config) (*tls.Conn, error) {
	conn, err := d.Dial(ctx, peerIP, port, localIPv6IfIndex)
	if err != nil {
		return nil, err
	}

	tlsConn := tls.Client(conn, tlsConfig)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("TLS handshake failed: %w", err)
	}
	return tlsConn, nil
}
