package connection

import (
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"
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

func TestIdleTimeoutReaderAllowsLongBusyStreams(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go func() {
		for i := 0; i < 8; i++ { // 400ms in total, longer than the idle limit
			time.Sleep(50 * time.Millisecond)
			_, _ = b.Write([]byte{1})
		}
	}()
	r := IdleTimeoutReader(a, 200*time.Millisecond)
	if _, err := io.ReadFull(r, make([]byte, 8)); err != nil {
		t.Fatalf("busy stream timed out: %v", err)
	}
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("silent stream: got %v, want deadline error", err)
	}
}
