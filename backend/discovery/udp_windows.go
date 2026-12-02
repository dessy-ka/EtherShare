//go:build windows

package discovery

import (
	"encoding/binary"
	"fmt"
	"net"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	wsIP_UNICAST_IF   = 31 // IPPROTO_IP option on Windows
	wsIP_MULTICAST_IF = 9  // IPPROTO_IP option on Windows
)

// configureIPv4BroadcastSocket binds to the adapter's IPv4 address (or wildcard if none),
// enables SO_BROADCAST, and sets IP_UNICAST_IF in network byte order (Appendix C.10).
func configureIPv4BroadcastSocket(fd uintptr, ifIndex uint32) error {
	handle := windows.Handle(fd)

	// Enable SO_BROADCAST
	if err := windows.SetsockoptInt(handle, windows.SOL_SOCKET, windows.SO_BROADCAST, 1); err != nil {
		return fmt.Errorf("setsockopt SO_BROADCAST: %w", err)
	}

	// Set IP_UNICAST_IF in network byte order (big-endian / htonl)
	if ifIndex > 0 {
		var idxBytes [4]byte
		binary.BigEndian.PutUint32(idxBytes[:], ifIndex)
		idxNetOrder := *(*int32)(unsafeInt32Ptr(&idxBytes))
		if err := windows.SetsockoptInt(handle, windows.IPPROTO_IP, wsIP_UNICAST_IF, int(idxNetOrder)); err != nil {
			return fmt.Errorf("setsockopt IP_UNICAST_IF: %w", err)
		}

		if err := windows.SetsockoptInt(handle, windows.IPPROTO_IP, wsIP_MULTICAST_IF, int(idxNetOrder)); err != nil {
			return fmt.Errorf("setsockopt IP_MULTICAST_IF: %w", err)
		}
	}

	return nil
}

// listenConfigForIPv4Sender returns a net.ListenConfig that configures SO_BROADCAST and IP_UNICAST_IF.
func listenConfigForIPv4Sender(ifIndex uint32) net.ListenConfig {
	return net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			err := c.Control(func(fd uintptr) {
				sockErr = configureIPv4BroadcastSocket(fd, ifIndex)
			})
			if err != nil {
				return err
			}
			return sockErr
		},
	}
}

func unsafeInt32Ptr(b *[4]byte) *int32 {
	// Convert 4 big-endian bytes to host-int32 representation expected by SetsockoptInt
	v := int32(binary.LittleEndian.Uint32(b[:]))
	return &v
}
