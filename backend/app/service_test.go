package app

import (
	"testing"

	"ethershare/backend/discovery"
	"ethershare/backend/transfer"
)

func TestRemoteHostWithoutPort(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"169.254.1.2:54321", "169.254.1.2"},
		{"[fe80::1%12]:45876", "fe80::1%12"},
		{"169.254.1.2", "169.254.1.2"},
	}
	for _, tc := range cases {
		if got := remoteHostWithoutPort(tc.in); got != tc.want {
			t.Errorf("remoteHostWithoutPort(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRetryTransferRejectsMissingJob(t *testing.T) {
	svc := &Service{
		transferQueue: transfer.NewQueue(2, nil),
		pausedIDs:     make(map[string]bool),
		outboundJobs:  make(map[string]*outboundJob),
		activeCancels: make(map[string]func()),
	}
	if err := svc.RetryTransfer("missing-id"); err == nil {
		t.Fatal("expected RetryTransfer to fail for missing job")
	}
	_ = discovery.TransferPort
}
