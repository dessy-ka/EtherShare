package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"ethershare/backend/discovery"
	"ethershare/backend/security"
	"ethershare/backend/storage"
	"ethershare/backend/transfer"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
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
		activeCancels: make(map[string]context.CancelFunc),
	}
	if err := svc.RetryTransfer("missing-id"); err == nil {
		t.Fatal("expected RetryTransfer to fail for missing job")
	}
}

func TestStatSelectedPathsReturnsNativePaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drop.txt")
	if err := os.WriteFile(path, []byte("drop"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := statSelectedPaths([]string{path})
	if len(got) != 1 {
		t.Fatalf("got %d selected paths, want 1", len(got))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Path != path && got[0].Path != abs {
		t.Fatalf("path = %q, want %q", got[0].Path, path)
	}
	if got[0].Name != "drop.txt" || got[0].Size != 4 || got[0].IsDir {
		t.Fatalf("unexpected selected file: %+v", got[0])
	}
}

type notificationSpy struct {
	sent []notifications.NotificationOptions
}

func (n *notificationSpy) SendNotification(options notifications.NotificationOptions) error {
	n.sent = append(n.sent, options)
	return nil
}

func TestDesktopNotificationsRespectSetting(t *testing.T) {
	db, err := storage.NewDatabase(filepath.Join(t.TempDir(), "notify.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(""); err != nil {
		t.Fatal(err)
	}
	settings := storage.NewSettingsStore(db)
	spy := &notificationSpy{}
	svc := &Service{settingsStore: settings, notifications: spy}
	if err := settings.Set("show_notifications", "0"); err != nil {
		t.Fatal(err)
	}
	svc.notifyDesktop("Transfer complete", "Finished")
	if len(spy.sent) != 0 {
		t.Fatal("disabled setting should not notify")
	}
	if err := settings.Set("show_notifications", "1"); err != nil {
		t.Fatal(err)
	}
	svc.notifyDesktop("Transfer complete", "Finished")
	if len(spy.sent) != 1 || spy.sent[0].Title != "Transfer complete" {
		t.Fatalf("notification not sent: %+v", spy.sent)
	}
	if err := settings.Set("show_notifications", "0"); err != nil {
		t.Fatal(err)
	}
	svc.notifyDesktop("Transfer complete", "Finished")
	if len(spy.sent) != 1 {
		t.Fatal("disabled setting should suppress notifications")
	}
}

func TestTrustedDeviceIDRequiresExactCertificateFingerprint(t *testing.T) {
	peers := []security.TrustedPeer{
		{DeviceID: "device-a", Fingerprint: "fingerprint-a"},
		{DeviceID: "device-b", Fingerprint: "fingerprint-b"},
	}
	if got := trustedDeviceIDForFingerprint(peers, "fingerprint-b"); got != "device-b" {
		t.Fatalf("trusted ID = %q, want device-b", got)
	}
	if got := trustedDeviceIDForFingerprint(peers, "untrusted"); got != "" {
		t.Fatalf("untrusted fingerprint resolved to device %q", got)
	}
}

func TestPausedQueuedTransferDoesNotStartItsWorker(t *testing.T) {
	q := transfer.NewQueue(1, nil)
	queued := &transfer.Transfer{ID: "paused-before-start", State: transfer.StateQueued}
	if err := q.Add(queued); err != nil {
		t.Fatal(err)
	}
	if err := q.Pause(queued.ID); err != nil {
		t.Fatal(err)
	}
	svc := &Service{transferQueue: q}
	svc.executeOutboundTransfer(queued, discovery.PeerEndpoint{}, nil)
	current, ok := q.Get(queued.ID)
	if !ok || current.State != transfer.StatePaused {
		t.Fatalf("queued pause was lost before worker start: %+v, found=%v", current, ok)
	}
}
