package network

import (
	"net"
	"testing"
)

func TestDecodeStatusFlags(t *testing.T) {
	var a EthernetAdapter
	// HardwareInterface (0x01) | ConnectorPresent (0x04)
	DecodeStatusFlags(0x01|0x04, &a)
	if !a.HardwareInterface || !a.ConnectorPresent {
		t.Fatalf("expected HardwareInterface and ConnectorPresent to be true")
	}
	if a.FilterInterface || a.NotMediaConnected || a.Paused {
		t.Fatalf("expected filter/disconnected/paused flags to be false")
	}

	var b EthernetAdapter
	// FilterInterface (0x02) | NotMediaConnected (0x10)
	DecodeStatusFlags(0x02|0x10, &b)
	if !b.FilterInterface || !b.NotMediaConnected {
		t.Fatalf("expected FilterInterface and NotMediaConnected to be true")
	}
}

func TestUSBEthernetAndVirtualScoring(t *testing.T) {
	usb := EthernetAdapter{
		Name:               "USB-C GbE",
		Description:        "Realtek USB GbE Family Controller",
		InterfaceIndex:     12,
		OperStatus:         IfOperStatusUp,
		MediaConnected:     true,
		HardwareInterface:  true,
		ConnectorPresent:   true,
		PhysicalMediumType: NdisPhysicalMediumUnspec, // 0 is common on USB dongles
		IPv6LinkLocal:      net.ParseIP("fe80::1234"),
	}
	EvaluateAndScore(&usb)
	if !usb.Eligible {
		t.Fatalf("expected USB Ethernet with HardwareInterface=true to be eligible, got reason: %s", usb.IneligibleReason)
	}

	hyperV := EthernetAdapter{
		Name:               "vEthernet",
		Description:        "Hyper-V Virtual Ethernet Adapter",
		InterfaceIndex:     5,
		OperStatus:         IfOperStatusUp,
		MediaConnected:     true,
		HardwareInterface:  false,
		PhysicalMediumType: NdisPhysicalMedium802_3,
	}
	EvaluateAndScore(&hyperV)

	best, err := SelectBestAdapter([]EthernetAdapter{hyperV, usb})
	if err != nil {
		t.Fatalf("SelectBestAdapter failed: %v", err)
	}
	if best.InterfaceIndex != usb.InterfaceIndex {
		t.Fatalf("expected USB physical adapter (%d) over Hyper-V (%d)", usb.InterfaceIndex, hyperV.InterfaceIndex)
	}
}

func TestLinkLocalChecks(t *testing.T) {
	if !IsIPv6LinkLocal(net.ParseIP("fe80::1")) {
		t.Fatal("expected fe80::1 to be IPv6 link-local")
	}
	if IsIPv6LinkLocal(net.ParseIP("2001:db8::1")) {
		t.Fatal("2001:db8::1 is not link-local")
	}
	if !IsIPv4LinkLocal(net.ParseIP("169.254.10.20")) {
		t.Fatal("expected 169.254.10.20 to be IPv4 APIPA")
	}
	if IsIPv4LinkLocal(net.ParseIP("192.168.1.10")) {
		t.Fatal("192.168.1.10 is not APIPA")
	}
}
