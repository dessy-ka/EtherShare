package discovery

import (
	"net"
	"time"
)

const (
	ServiceName      = "_lantransfer._tcp"
	ServiceDomain    = "local."
	MDNSPort         = 5353
	TransferPort     = 45876
	FallbackPort     = 45877
	ProtocolVersion  = uint16(1)
	MaxBeaconSize    = 512
	MaxDeviceNameLen = 128
)

// BeaconMagic identifies EtherShare UDP fallback discovery packets.
var BeaconMagic = [4]byte{'E', 'P', 'T', '1'}

// BeaconType identifies the UDP discovery message purpose.
type BeaconType uint8

const (
	BeaconAnnounce BeaconType = 1
	BeaconQuery    BeaconType = 2
	BeaconResponse BeaconType = 3
)

// PeerState represents the lifecycle state of a discovered peer.
type PeerState string

const (
	PeerSearching  PeerState = "searching"
	PeerDiscovered PeerState = "discovered"
	PeerAvailable  PeerState = "available"
	PeerConnecting PeerState = "connecting"
	PeerConnected  PeerState = "connected"
	PeerOffline    PeerState = "offline"
)

// PeerEndpoint represents a discovered peer on the local Ethernet link.
// Note: Zone identifiers are never stored on remote addresses; local zone is applied at dial time.
type PeerEndpoint struct {
	DeviceID        string    `json:"device_id"`
	DeviceName      string    `json:"device_name"`
	Addresses       []net.IP  `json:"addresses"`
	Port            int       `json:"port"`
	ProtocolVersion int       `json:"protocol_version"`
	Capabilities    uint32    `json:"capabilities"`
	Sources         []string  `json:"sources"` // "mdns", "udp_fallback"
	InterfaceIndex  uint32    `json:"interface_index"`
	LastSeen        time.Time `json:"last_seen"`
	State           PeerState `json:"state"`
	Trusted         bool      `json:"trusted"`
}

// BeaconMessage is the wire-level payload for UDP port 45877 fallback discovery (Appendix C.4).
type BeaconMessage struct {
	Magic           [4]byte
	ProtocolVersion uint16
	MessageType     BeaconType
	DeviceID        [16]byte
	DeviceNameLen   uint16
	DeviceName      string
	TCPPort         uint16
	Capabilities    uint32
	Nonce           [16]byte
}

// DiscoveryStatus reports the health of mDNS and UDP fallback discovery.
type DiscoveryStatus struct {
	MDNSActive        bool   `json:"mdns_active"`
	MDNSError         string `json:"mdns_error,omitempty"`
	UDPFallbackActive bool   `json:"udp_fallback_active"`
	UDPFallbackError  string `json:"udp_fallback_error,omitempty"`
	PeerCount         int    `json:"peer_count"`
}
