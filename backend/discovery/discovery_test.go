package discovery

import (
	"net"
	"testing"
	"time"
)

func TestBeaconRoundTripAndValidation(t *testing.T) {
	var id [16]byte
	copy(id[:], "0123456789abcdef")
	var nonce [16]byte
	copy(nonce[:], "fedcba9876543210")

	msg := BeaconMessage{
		Magic:           BeaconMagic,
		ProtocolVersion: ProtocolVersion,
		MessageType:     BeaconAnnounce,
		DeviceID:        id,
		DeviceNameLen:   uint16(len("DESKTOP-TEST")),
		DeviceName:      "DESKTOP-TEST",
		TCPPort:         TransferPort,
		Capabilities:    1,
		Nonce:           nonce,
	}

	raw, err := EncodeBeacon(msg)
	if err != nil {
		t.Fatalf("EncodeBeacon failed: %v", err)
	}
	decoded, err := DecodeBeacon(raw)
	if err != nil {
		t.Fatalf("DecodeBeacon failed: %v", err)
	}
	if decoded.DeviceName != "DESKTOP-TEST" || decoded.TCPPort != TransferPort {
		t.Fatalf("decoded mismatch: %+v", decoded)
	}

	// Reject bad magic
	raw[0] = 'X'
	if _, err := DecodeBeacon(raw); err == nil {
		t.Fatal("expected error for invalid magic")
	}

	// Reject oversized datagram
	oversized := make([]byte, MaxBeaconSize+1)
	if _, err := DecodeBeacon(oversized); err == nil {
		t.Fatal("expected error for oversized datagram")
	}
}

func TestPeerRegistryDeduplication(t *testing.T) {
	reg := NewPeerRegistry(nil)

	reg.Upsert(PeerEndpoint{
		DeviceID:   "peer-1",
		DeviceName: "PC-B",
		Addresses:  []net.IP{net.ParseIP("fe80::2")},
		Port:       45876,
		Sources:    []string{"mdns"},
		LastSeen:   time.Now(),
	})
	reg.Upsert(PeerEndpoint{
		DeviceID:   "peer-1",
		DeviceName: "PC-B",
		Addresses:  []net.IP{net.ParseIP("169.254.1.2")},
		Port:       45876,
		Sources:    []string{"udp_fallback"},
		LastSeen:   time.Now(),
	})

	peers := reg.GetAll()
	if len(peers) != 1 {
		t.Fatalf("expected 1 deduplicated peer, got %d", len(peers))
	}
	if len(peers[0].Addresses) != 2 || len(peers[0].Sources) != 2 {
		t.Fatalf("expected merged addresses and sources, got %+v", peers[0])
	}
}

func TestMergeIPsPrefersNewestAnnouncement(t *testing.T) {
	old := net.ParseIP("169.254.1.1")
	fresh := net.ParseIP("169.254.2.2")
	got := mergeIPs([]net.IP{old}, []net.IP{fresh})
	if len(got) != 2 || !got[0].Equal(fresh) {
		t.Fatalf("got %v, want fresh address first", got)
	}
}

func TestMergeIPsKeepsOnlyTheNewestAddresses(t *testing.T) {
	var old []net.IP
	for i := 1; i <= 12; i++ {
		old = append(old, net.IPv4(169, 254, 1, byte(i)))
	}
	fresh := net.ParseIP("169.254.9.9")
	got := mergeIPs(old, []net.IP{fresh})
	if len(got) != maxPeerAddresses || !got[0].Equal(fresh) {
		t.Fatalf("got %d addresses, first %v; want %d with the fresh one first", len(got), got[0], maxPeerAddresses)
	}
}
