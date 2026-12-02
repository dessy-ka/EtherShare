package network

import (
	"encoding/binary"
	"net"
)

// IsIPv6LinkLocal reports whether ip is in fe80::/10.
func IsIPv6LinkLocal(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip16 := ip.To16()
	if ip16 == nil || ip.To4() != nil {
		return false
	}
	return ip16.IsLinkLocalUnicast()
}

// IsIPv4LinkLocal reports whether ip is an APIPA address in 169.254.0.0/16.
func IsIPv4LinkLocal(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	return ip4[0] == 169 && ip4[1] == 254
}

// GetLinkLocalAddresses returns the usable IPv6 and IPv4 link-local addresses for an adapter.
func GetLinkLocalAddresses(adapter EthernetAdapter) (ipv6 net.IP, ipv4 net.IP) {
	if IsIPv6LinkLocal(adapter.IPv6LinkLocal) {
		ipv6 = adapter.IPv6LinkLocal
	}
	if IsIPv4LinkLocal(adapter.IPv4LinkLocal) {
		ipv4 = adapter.IPv4LinkLocal
	}
	return ipv6, ipv4
}

// GetPreferredAddress returns the preferred link-local address (IPv6 preferred, IPv4 fallback).
func GetPreferredAddress(adapter EthernetAdapter) (addr net.IP, family string) {
	if IsIPv6LinkLocal(adapter.IPv6LinkLocal) {
		return adapter.IPv6LinkLocal, "tcp6"
	}
	if IsIPv4LinkLocal(adapter.IPv4LinkLocal) {
		return adapter.IPv4LinkLocal, "tcp4"
	}
	if adapter.IPv4LinkLocal != nil {
		return adapter.IPv4LinkLocal, "tcp4"
	}
	return nil, ""
}

// DirectedBroadcast computes the IPv4 subnet-directed broadcast address from an IP and prefix length.
// Returns 255.255.255.255 if the inputs are invalid.
func DirectedBroadcast(ip net.IP, prefixLen uint8) net.IP {
	ip4 := ip.To4()
	if ip4 == nil || prefixLen > 32 {
		return net.IPv4bcast
	}
	mask := net.CIDRMask(int(prefixLen), 32)
	ipUint := binary.BigEndian.Uint32(ip4)
	maskUint := binary.BigEndian.Uint32(mask)
	bcastUint := ipUint | ^maskUint
	out := make(net.IP, 4)
	binary.BigEndian.PutUint32(out, bcastUint)
	return out
}
