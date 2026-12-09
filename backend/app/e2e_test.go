package app

// End-to-end tests: two Services pairing and transferring over loopback TCP.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ethershare/backend/connection"
	"ethershare/backend/discovery"
	"ethershare/backend/network"
	"ethershare/backend/security"
	"ethershare/backend/storage"
	"ethershare/backend/transfer"
)

type loopbackAdapter struct{}

func (loopbackAdapter) Enumerate() ([]network.EthernetAdapter, error) {
	return []network.EthernetAdapter{{InterfaceIndex: 1, MediaConnected: true}}, nil
}

func (loopbackAdapter) SelectBest(a []network.EthernetAdapter) (*network.EthernetAdapter, error) {
	return &a[0], nil
}

func newTestService(t *testing.T) *Service {
	t.Helper()
	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	db, err := storage.NewDatabase(filepath.Join(dir, "test.db"), logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(""); err != nil {
		t.Fatal(err)
	}
	keys, err := security.NewFileKeyStore(filepath.Join(dir, "keys"))
	if err != nil {
		t.Fatal(err)
	}
	sec, err := security.NewManager(dir, "test-pc", keys, nil, logger)
	if err != nil {
		t.Fatal(err)
	}
	netMgr := network.NewManager(loopbackAdapter{}, logger)
	if err := netMgr.RefreshAdapters(); err != nil {
		t.Fatal(err)
	}

	s := &Service{
		logger: logger, dataDir: dir, db: db,
		deviceStore:    storage.NewDeviceStore(db),
		transferStore:  storage.NewTransferStore(db),
		settingsStore:  storage.NewSettingsStore(db),
		networkMgr:     netMgr,
		discoveryEng:   discovery.NewEngine(sec.GetIdentity().DeviceID, "test-pc", 0, logger),
		connMgr:        connection.NewManager(logger),
		securityMgr:    sec,
		transferQueue:  transfer.NewQueue(2, logger),
		sendSem:        make(chan struct{}, 2),
		incomingReqs:   map[string]*IncomingRequest{},
		activeCancels:  map[string]context.CancelFunc{},
		activeSessions: map[string]*connection.Session{},
		activeRunIDs:   map[string]uint64{},
		pausedIDs:      map[string]bool{},
		pausedRunIDs:   map[string]uint64{},
		outboundJobs:   map[string]*outboundJob{},
		inboundRuns:    map[string]*inboundRun{},
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	if err := s.settingsStore.Set("receive_directory", filepath.Join(dir, "received")); err != nil {
		t.Fatal(err)
	}
	s.connMgr.OnNewSession(s.handleInboundSession)
	if err := s.connMgr.Start(s.ctx, "127.0.0.1", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.cancel()
		_ = s.connMgr.Stop()
		time.Sleep(100 * time.Millisecond) // let handlers finish before the temp dir goes
		_ = db.Close()
	})
	return s
}

func announce(from, to *Service) {
	from.discoveryEng.GetRegistry().Upsert(discovery.PeerEndpoint{
		DeviceID: to.securityMgr.GetIdentity().DeviceID, DeviceName: "peer",
		Addresses: []net.IP{net.ParseIP("127.0.0.1")}, Port: to.connMgr.ListeningPort(), LastSeen: time.Now(),
	})
}

func pairedServices(t *testing.T) (sender, receiver *Service) {
	t.Helper()
	sender, receiver = newTestService(t), newTestService(t)
	announce(sender, receiver)
	announce(receiver, sender)
	code, err := receiver.GeneratePairingCode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.InitiatePairing(receiver.securityMgr.GetIdentity().DeviceID, code["code"].(string)); err != nil {
		t.Fatalf("pairing: %v", err)
	}
	eventually(t, "receiver to trust sender", func() bool {
		return receiver.deviceStore.IsTrusted(sender.securityMgr.GetIdentity().DeviceID)
	})
	return sender, receiver
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func status(s *Service, id string) string {
	rec, err := s.transferStore.GetTransfer(id)
	if err != nil {
		return ""
	}
	return rec.Status
}

func accept(t *testing.T, receiver *Service, id string) {
	t.Helper()
	eventually(t, "incoming request", func() bool { return receiver.AcceptTransfer(id) == nil })
}

func streaming(s *Service, id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.inboundRuns[id] != nil
}

func bigFile(t *testing.T) (string, []byte) {
	t.Helper()
	data := bytes.Repeat([]byte("ethershare-0123456789"), 6<<20)
	path := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

func receivedFile(t *testing.T, receiver *Service, name string) []byte {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(receiver.settingsStore.GetReceiveDirectory(), name))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLargeFolderTransfers(t *testing.T) {
	sender, receiver := pairedServices(t)
	folder := filepath.Join(t.TempDir(), "photos")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	const count = 600
	for i := 0; i < count; i++ {
		if err := os.WriteFile(filepath.Join(folder, fmt.Sprintf("IMG_%04d.jpg", i)), []byte(fmt.Sprint(i)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{folder})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "both sides to complete", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if got := receivedFile(t, receiver, filepath.Join("photos", "IMG_0599.jpg")); string(got) != "599" {
		t.Fatalf("last file = %q", got)
	}
}

func TestReceiverPauseThenSenderResume(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, data := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming", func() bool { return streaming(receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides to pause", func() bool {
		return !streaming(receiver, id) && status(sender, id) == "paused" && status(receiver, id) == "paused"
	})
	if err := sender.ResumeTransfer(id); err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "completion after resume", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("resumed file differs from source")
	}
}

func TestReceiverCanResumeItsOwnPause(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, data := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming", func() bool { return streaming(receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides to pause", func() bool {
		return !streaming(receiver, id) && status(sender, id) == "paused" && status(receiver, id) == "paused"
	})
	// No accept() here: the receiver asked for this resume, so there is no second prompt.
	if err := receiver.ResumeTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "completion after receiver resume", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("resumed file differs from source")
	}
}

func TestResumeRequestIsOnlyHonouredForPausedOwnTransfers(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming", func() bool { return streaming(receiver, id) })
	// Running (not paused) transfers are not resumable, from either side.
	if tr, ok := receiver.transferQueue.Get(id); ok {
		if err := receiver.requestSenderResume(tr); err == nil {
			t.Fatal("resume of an active transfer was accepted")
		}
	}
	// A resume flag that was never requested must not skip the prompt.
	if receiver.consumeResumeRequest(id, sender.securityMgr.GetIdentity().DeviceID) {
		t.Fatal("unrequested resume bypassed approval")
	}
}

func TestReceiverCancelStopsBothSides(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming", func() bool { return streaming(receiver, id) })
	if err := receiver.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides to cancel", func() bool {
		return !streaming(receiver, id) && status(sender, id) == "cancelled" && status(receiver, id) == "cancelled"
	})
	if _, err := os.Stat(filepath.Join(receiver.settingsStore.GetReceiveDirectory(), "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("cancelled file was published (err=%v)", err)
	}
	if left, _ := os.ReadDir(filepath.Join(receiver.dataDir, "tmp")); len(left) != 0 {
		t.Fatalf("%d temp files left behind", len(left))
	}
}

func TestCancelWhilePausedIsRefusedOnResume(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming", func() bool { return streaming(receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides to pause", func() bool {
		return !streaming(receiver, id) && status(sender, id) == "paused" && status(receiver, id) == "paused"
	})
	if err := receiver.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	if err := sender.ResumeTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "sender to learn of the cancel", func() bool { return status(sender, id) == "cancelled" })
	if status(receiver, id) != "cancelled" {
		t.Fatalf("receiver status = %s", status(receiver, id))
	}
	receiver.mu.RLock()
	_, prompted := receiver.incomingReqs[id]
	receiver.mu.RUnlock()
	if prompted {
		t.Fatal("receiver prompted the user for a cancelled transfer")
	}
}
