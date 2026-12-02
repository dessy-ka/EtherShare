package connection

import (
	"net"
	"testing"
)

func TestBuildEndpointIPv6Zone(t *testing.T) {
	ip6 := net.ParseIP("fe80::1a2b:3c4d:5e6f:7080")
	network, endpoint, err := BuildEndpoint(ip6, 45876, 17)
	if err != nil {
		t.Fatalf("BuildEndpoint failed: %v", err)
	}
	if network != "tcp6" {
		t.Fatalf("expected tcp6, got %s", network)
	}
	if endpoint != "[fe80::1a2b:3c4d:5e6f:7080%17]:45876" {
		t.Fatalf("unexpected endpoint: %s", endpoint)
	}

	// Missing local interface index for link-local IPv6 must fail
	if _, _, err := BuildEndpoint(ip6, 45876, 0); err == nil {
		t.Fatal("expected error when IPv6 link-local has zero interface index")
	}
}
