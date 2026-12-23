package app

// End-to-end tests: two Services pairing and transferring over loopback TCP.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ethershare/backend/connection"
	"ethershare/backend/discovery"
	"ethershare/backend/files"
	"ethershare/backend/network"
	"ethershare/backend/protocol"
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
		runDone:        map[string]chan struct{}{},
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
	sender.sendDelay = 100 * time.Millisecond // keeps transfers mid-flight however fast the machine is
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

func eventually(t *testing.T, what string, ok func() bool, dump ...func() string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			if len(dump) > 0 {
				t.Fatalf("timed out waiting for %s: %s", what, dump[0]())
			}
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
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	waitBothPaused(t, sender, receiver, id)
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
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	waitBothPaused(t, sender, receiver, id)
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
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	// Running (not paused) transfers are not resumable, from either side.
	if err := receiver.ResumeTransfer(id); err == nil {
		t.Fatal("resume of an active transfer was accepted")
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
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := receiver.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides to cancel", func() bool {
		return !streaming(receiver, id) && status(sender, id) == "cancelled" && status(receiver, id) == "cancelled"
	}, func() string { return dumpState(sender, receiver, id) })
	if _, err := os.Stat(filepath.Join(receiver.settingsStore.GetReceiveDirectory(), "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("cancelled file was published (err=%v): %s", err, dumpState(sender, receiver, id))
	}
	if left, _ := os.ReadDir(filepath.Join(receiver.dataDir, "tmp")); len(left) != 0 {
		t.Fatalf("%d temp files left behind", len(left))
	}
}

// A cancel made while the transfer is paused (no connection open) must still reach the
// other computer, so both sides show it cancelled at once.
func TestCancelWhilePausedReachesTheOtherSide(t *testing.T) {
	for _, who := range []string{"receiver", "sender"} {
		t.Run(who+" pauses then cancels", func(t *testing.T) {
			sender, receiver := pairedServices(t)
			path, _ := bigFile(t)
			id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
			if err != nil {
				t.Fatal(err)
			}
			accept(t, receiver, id)
			eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
			actor := receiver
			if who == "sender" {
				actor = sender
			}
			if err := actor.PauseTransfer(id); err != nil {
				t.Fatal(err)
			}
			waitBothPaused(t, sender, receiver, id)
			if err := actor.CancelTransfer(id); err != nil {
				t.Fatal(err)
			}
			eventually(t, "both sides to show cancelled", func() bool {
				return status(sender, id) == "cancelled" && status(receiver, id) == "cancelled"
			}, func() string { return dumpState(sender, receiver, id) })
			for _, s := range []*Service{sender, receiver} {
				if st, _ := s.transferQueue.State(id); st != "cancelled" {
					t.Fatalf("in-memory state = %q, want cancelled", st)
				}
			}
			if left, _ := os.ReadDir(filepath.Join(receiver.dataDir, "tmp")); len(left) != 0 {
				t.Fatalf("%d temp files left behind", len(left))
			}
		})
	}
}

// If the cancel notice never arrives (peer unreachable), resuming must still end cleanly.
func TestSenderResumeAfterLostReceiverCancelNotice(t *testing.T) {
	sender, receiver, id, _ := pausedPair(t)
	receiver.noCancelNotice = true
	if err := receiver.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	if status(sender, id) == "cancelled" {
		t.Fatal("sender should not know yet")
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

func TestReceiverResumeAfterLostSenderCancelNotice(t *testing.T) {
	sender, receiver, id, _ := pausedPair(t)
	sender.noCancelNotice = true
	if err := sender.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	if status(receiver, id) == "cancelled" {
		t.Fatal("receiver should not know yet")
	}
	err := receiver.ResumeTransfer(id)
	if err == nil || !strings.Contains(err.Error(), "cancelled this transfer") {
		t.Fatalf("want a clear 'cancelled this transfer' message, got %v", err)
	}
	if strings.Contains(err.Error(), "not paused") {
		t.Fatalf("message must not say 'not paused': %v", err)
	}
	if status(receiver, id) != "cancelled" {
		t.Fatalf("receiver should now show cancelled, got %s", status(receiver, id))
	}
}

// Only the real other side of a transfer may cancel it by notice.
func TestCancelNoticeFromAnotherPeerIsIgnored(t *testing.T) {
	sender, receiver, id, _ := pausedPair(t)
	receiver.applyPeerCancel(id, "some-other-device")
	sender.applyPeerCancel(id, "some-other-device")
	if status(sender, id) != "paused" || status(receiver, id) != "paused" {
		t.Fatalf("a stranger cancelled the transfer: sender=%s receiver=%s", status(sender, id), status(receiver, id))
	}
}

// pausedPair starts a transfer and pauses it from the receiver.
func pausedPair(t *testing.T) (sender, receiver *Service, id string, data []byte) {
	t.Helper()
	sender, receiver = pairedServices(t)
	path, data := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	waitBothPaused(t, sender, receiver, id)
	return sender, receiver, id, data
}

// dumpState describes both sides for a failure message: statuses plus every file on disk.
func dumpState(sender, receiver *Service, id string) string {
	list := func(dir string) string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return "(" + err.Error() + ")"
		}
		out := ""
		for _, e := range entries {
			size := int64(-1)
			if info, err := e.Info(); err == nil {
				size = info.Size()
			}
			out += fmt.Sprintf(" %s=%d", e.Name(), size)
		}
		return "[" + out + " ]"
	}
	return fmt.Sprintf("sender=%q receiver=%q streaming=%v tmp=%s received=%s",
		status(sender, id), status(receiver, id), streaming(receiver, id),
		list(filepath.Join(receiver.dataDir, "tmp")), list(receiver.settingsStore.GetReceiveDirectory()))
}

// waitBothPaused waits for both sides to settle as paused, and reports what each
// side actually looked like if they never do.
func waitBothPaused(t *testing.T, sender, receiver *Service, id string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if !streaming(receiver, id) && status(sender, id) == "paused" && status(receiver, id) == "paused" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for both sides to pause: receiver streaming=%v, sender=%q, receiver=%q",
				streaming(receiver, id), status(sender, id), status(receiver, id))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// restart simulates closing and reopening the app: memory is lost, the database stays.
func restart(t *testing.T, s *Service) {
	t.Helper()
	s.transferQueue.Clear() // keep the same queue object: old goroutines may still hold it
	s.mu.Lock()
	s.outboundJobs = map[string]*outboundJob{}
	s.pausedIDs = map[string]bool{}
	s.pausedRunIDs = map[string]uint64{}
	s.mu.Unlock()
	if err := s.transferStore.InterruptOpenTransfers(); err != nil {
		t.Fatal(err)
	}
}

func TestReceiverResumeAfterSenderRestart(t *testing.T) {
	sender, receiver, id, data := pausedPair(t)
	restart(t, sender)
	if err := receiver.ResumeTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("file differs after sender restart")
	}
}

func TestReceiverResumeAfterReceiverRestart(t *testing.T) {
	sender, receiver, id, data := pausedPair(t)
	restart(t, receiver)
	if err := receiver.ResumeTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("file differs after receiver restart")
	}
}

func TestPauseAndResumeIgnoredOnceTransferFinished(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	for _, s := range []*Service{sender, receiver} {
		if err := s.PauseTransfer(id); err == nil {
			t.Fatal("finished transfer accepted a pause")
		}
		if err := s.ResumeTransfer(id); err == nil {
			t.Fatal("finished transfer accepted a resume")
		}
		if got := status(s, id); got != "completed" {
			t.Fatalf("finished transfer status changed to %q", got)
		}
	}
}

func TestResumeRequestFromAnotherPeerIsRefused(t *testing.T) {
	sender, receiver, id, _ := pausedPair(t)
	other := newTestService(t)
	announce(sender, other)
	announce(other, sender)
	code, err := other.GeneratePairingCode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.InitiatePairing(other.securityMgr.GetIdentity().DeviceID, code["code"].(string)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "other to trust sender", func() bool {
		return other.deviceStore.IsTrusted(sender.securityMgr.GetIdentity().DeviceID)
	})
	// A trusted third computer must not be able to restart someone else's transfer.
	err = other.requestSenderResume(id, sender.securityMgr.GetIdentity().DeviceID, "sender", "paused")
	if err == nil {
		t.Fatal("third peer resumed a transfer that is not its own")
	}
	if got := status(sender, id); got != "paused" {
		t.Fatalf("sender status = %q after refused request, want paused", got)
	}
	_ = receiver
}

func TestSenderPauseThenSenderResume(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, data := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := sender.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "sender pause to settle", func() bool {
		return status(sender, id) == "paused" && !streaming(receiver, id)
	})
	if err := sender.ResumeTransfer(id); err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("file differs after sender pause/resume")
	}
}

func TestRepeatedPauseResumeCyclesKeepFileIntact(t *testing.T) {
	sender, receiver, id, data := pausedPair(t)
	for cycle := 0; cycle < 3; cycle++ {
		if err := receiver.ResumeTransfer(id); err != nil {
			t.Fatalf("cycle %d resume: %v", cycle, err)
		}
		eventually(t, "streaming or done", func() bool {
			return streaming(receiver, id) || status(receiver, id) == "completed"
		})
		if status(receiver, id) == "completed" {
			break
		}
		if err := receiver.PauseTransfer(id); err != nil {
			// The transfer may have finished between the check and the pause.
			if status(receiver, id) == "completed" {
				break
			}
			t.Fatalf("cycle %d pause: %v", cycle, err)
		}
		eventually(t, "pause to settle", func() bool {
			return !streaming(receiver, id) && (status(receiver, id) == "paused" || status(receiver, id) == "completed")
		})
	}
	if status(receiver, id) == "paused" {
		if err := receiver.ResumeTransfer(id); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("file differs after repeated pause/resume")
	}
	if left, _ := os.ReadDir(filepath.Join(receiver.dataDir, "tmp")); len(left) != 0 {
		t.Fatalf("%d temp files left behind", len(left))
	}
}

func TestSenderCancelStopsBothSidesAndRemovesPartials(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := sender.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both sides to cancel", func() bool {
		return !streaming(receiver, id) && status(sender, id) == "cancelled" && status(receiver, id) == "cancelled"
	}, func() string { return dumpState(sender, receiver, id) })
	if _, err := os.Stat(filepath.Join(receiver.settingsStore.GetReceiveDirectory(), "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("cancelled file was published (err=%v): %s", err, dumpState(sender, receiver, id))
	}
	if left, _ := os.ReadDir(filepath.Join(receiver.dataDir, "tmp")); len(left) != 0 {
		t.Fatalf("%d partial files left behind", len(left))
	}
	// A cancelled transfer cannot be paused or resumed back to life.
	for _, s := range []*Service{sender, receiver} {
		if s.PauseTransfer(id) == nil || s.ResumeTransfer(id) == nil {
			t.Fatal("cancelled transfer accepted pause/resume")
		}
		if got := status(s, id); got != "cancelled" {
			t.Fatalf("status changed to %q", got)
		}
	}
}

// The UI polls the transfer list while progress is being written; what it receives is
// serialised outside any lock, so it must be a snapshot, not the live objects.
func TestTransferListIsSafeToReadWhileStreaming(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for status(receiver, id) != "completed" || status(sender, id) != "completed" {
			for _, s := range []*Service{sender, receiver} {
				if _, err := json.Marshal(s.GetActiveTransfers()); err != nil {
					t.Error(err)
					return
				}
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("transfer did not complete")
	}
}

func TestRequestDisappearsWhenSenderCancelsBeforeApproval(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "request to appear", func() bool { return len(receiver.GetIncomingRequests()) == 1 })
	if err := sender.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "request to be withdrawn", func() bool { return len(receiver.GetIncomingRequests()) == 0 })
	// Answering a request that is already gone is an error, not a hang.
	done := make(chan error, 1)
	go func() { done <- receiver.AcceptTransfer(id) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepting a withdrawn request succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("AcceptTransfer hung")
	}
}

func TestRepeatedAcceptClicksNeverBlock(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "request to appear", func() bool { return len(receiver.GetIncomingRequests()) == 1 })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 5; i++ {
			_ = receiver.AcceptTransfer(id)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("repeated Accept calls blocked")
	}
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
}

func TestDeviceNameIsValidated(t *testing.T) {
	svc := newTestService(t)
	for _, bad := range []string{"", "   ", "a\x00b", "tab\there", string(bytes.Repeat([]byte("x"), 65))} {
		if err := svc.UpdateSetting("device_name", bad); err == nil {
			t.Fatalf("device name %q accepted", bad)
		}
	}
	if err := svc.UpdateSetting("device_name", "  Desmond's PC  "); err != nil {
		t.Fatal(err)
	}
	if got := svc.securityMgr.GetIdentity().DisplayName; got != "Desmond's PC" {
		t.Fatalf("display name = %q, want trimmed value", got)
	}
}

func TestSendReturnsBeforeHashingAndShowsPreparing(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, data := bigFile(t)
	start := time.Now()
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := sender.transferQueue.State(id); got != transfer.StatePreparing {
		t.Fatalf("state right after SendFiles = %q (call took %v), want preparing", got, time.Since(start))
	}
	accept(t, receiver, id)
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	if !bytes.Equal(receivedFile(t, receiver, "big.bin"), data) {
		t.Fatal("file differs")
	}
}

func TestCancelDuringPreparingSendsNothing(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "cancelled", func() bool {
		st, _ := sender.transferQueue.State(id)
		return st == transfer.StateCancelled
	})
	time.Sleep(1500 * time.Millisecond) // hashing would have finished and offered by now
	if n := len(receiver.GetIncomingRequests()); n != 0 {
		t.Fatalf("receiver got %d offers from a cancelled transfer", n)
	}
	if st, _ := sender.transferQueue.State(id); st != transfer.StateCancelled {
		t.Fatalf("state = %q after the dust settled, want cancelled", st)
	}
	if rec, err := sender.transferStore.GetTransfer(id); err == nil && rec.Status != "cancelled" {
		t.Fatalf("persisted status = %q, want cancelled or absent", rec.Status)
	}
}

func TestBadSelectionIsStillReportedImmediately(t *testing.T) {
	sender, receiver := pairedServices(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "real.txt")
	os.WriteFile(target, []byte("x"), 0o600)
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{link}); err == nil {
		t.Fatal("symlink selection accepted")
	}
}

// pausedPairWithPath is pausedPair that also returns the source file's path.
func pausedPairWithPath(t *testing.T) (sender, receiver *Service, id, path string) {
	t.Helper()
	sender, receiver = pairedServices(t)
	path, _ = bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "streaming with data on disk", func() bool { return streaming(receiver, id) && hasPartial(receiver) }, func() string { return dumpState(sender, receiver, id) })
	if err := receiver.PauseTransfer(id); err != nil {
		t.Fatal(err)
	}
	waitBothPaused(t, sender, receiver, id)
	return sender, receiver, id, path
}

func editInPlace(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("EDITED"), 10); err != nil {
		t.Fatal(err)
	}
	f.Close()
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func TestResumeRefusedUpFrontWhenSourceChangedWhilePaused(t *testing.T) {
	sender, _, id, path := pausedPairWithPath(t)
	editInPlace(t, path)
	err := sender.ResumeTransfer(id)
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("resume error = %v, want a 'changed' refusal", err)
	}
	if got := status(sender, id); got != "paused" {
		t.Fatalf("status = %q, want it left paused", got)
	}
}

func TestResumeAfterSenderRestartFailsClearlyWhenSourceChanged(t *testing.T) {
	sender, receiver, id, path := pausedPairWithPath(t)
	restart(t, sender)
	editInPlace(t, path)
	if err := receiver.ResumeTransfer(id); err != nil {
		t.Fatal(err) // the request itself is accepted; verification runs in the background
	}
	eventually(t, "sender to fail the transfer", func() bool {
		return status(sender, id) == "failed"
	})
	rec, _ := sender.transferStore.GetTransfer(id)
	if rec == nil || !strings.Contains(rec.ErrorMessage, "changed") {
		t.Fatalf("failure message = %+v, want it to say the source changed", rec)
	}
	if got := status(receiver, id); got == "completed" {
		t.Fatal("receiver completed a transfer whose source changed")
	}
}

func TestDiskCheckSubtractsAlreadyReceivedBytes(t *testing.T) {
	_, receiver := pairedServices(t)
	recv := receiver.settingsStore.GetReceiveDirectory()
	offer := &protocol.FileOfferMessage{TransferID: "t-disk", TotalSize: 1000, Files: []protocol.ManifestEntry{
		{FileID: 1, RelativePath: "a.bin", SizeBytes: 600}, {FileID: 2, RelativePath: "b.bin", SizeBytes: 400},
	}}
	if got := receiver.bytesStillNeeded(offer, recv); got != 1000 {
		t.Fatalf("fresh transfer needs %d, want 1000", got)
	}
	w, err := files.NewSafeWriter(recv, filepath.Join(receiver.dataDir, "tmp"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(w.TempPathFor("t-disk", 1, "a.bin"), bytes.Repeat([]byte("x"), 500), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := receiver.bytesStillNeeded(offer, recv); got != 500 {
		t.Fatalf("with 500 bytes already received needs %d, want 500", got)
	}
}

func TestCancelPausedReceiveDeletesPartialsNow(t *testing.T) {
	sender, receiver, id, _ := pausedPairWithPath(t)
	tmp := filepath.Join(receiver.dataDir, "tmp")
	if left, _ := os.ReadDir(tmp); len(left) == 0 {
		t.Fatalf("test setup: expected a partial file while paused: %s", dumpState(sender, receiver, id))
	}
	if err := receiver.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("%d partial files left after cancelling a paused receive", len(left))
	}
	if got := status(receiver, id); got != "cancelled" {
		t.Fatalf("status = %q, want cancelled", got)
	}
}

func TestCancelInterruptedReceiveAfterRestart(t *testing.T) {
	_, receiver, id, _ := pausedPairWithPath(t)
	restart(t, receiver)
	if err := receiver.CancelTransfer(id); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(filepath.Join(receiver.dataDir, "tmp")); len(left) != 0 {
		t.Fatalf("%d partial files left", len(left))
	}
	if got := status(receiver, id); got != "cancelled" {
		t.Fatalf("status = %q, want cancelled", got)
	}
	// A cancelled receive must stay cancelled: no resume.
	if err := receiver.ResumeTransfer(id); err == nil {
		t.Fatal("cancelled receive could be resumed")
	}
}

// hasPartial reports whether the receiver already has bytes in a partial file, so tests
// that pause or cancel do so mid-file rather than before any data arrived.
func hasPartial(s *Service) bool {
	dir := filepath.Join(s.dataDir, "tmp")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		// os.Stat, not DirEntry.Info: on Windows a directory listing reports 0 bytes for a
		// file that is still open for writing.
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

func TestPauseAndCancelAreRefusedOnceTheTransferIsFinishing(t *testing.T) {
	s := newTestService(t)
	s.inboundRuns["t1"] = &inboundRun{finishing: true}
	if err := s.PauseTransfer("t1"); !errors.Is(err, errTransferFinishing) {
		t.Fatalf("pause = %v, want errTransferFinishing", err)
	}
	if err := s.CancelTransfer("t1"); !errors.Is(err, errTransferFinishing) {
		t.Fatalf("cancel = %v, want errTransferFinishing", err)
	}
	if s.inboundRuns["t1"].stop != nil {
		t.Fatal("a finishing transfer must not be marked as stopped")
	}
}

// Pending approvals must not use up the sender's transfer slots: every offer
// reaches the receiver, however many are waiting for an answer.
func TestAllPendingOffersReachReceiverBeyondSendLimit(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, data := bigFile(t)
	peer := receiver.securityMgr.GetIdentity().DeviceID

	const n = 5 // well above the sender's limit of 2
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		id, err := sender.SendFiles(peer, []string{path})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	eventually(t, "all offers to appear", func() bool { return len(receiver.GetIncomingRequests()) == n })

	// The queue order is stable between reads and oldest first.
	first := receiver.GetIncomingRequests()
	for i := 0; i < 20; i++ {
		again := receiver.GetIncomingRequests()
		for j := range first {
			if first[j].TransferID != again[j].TransferID {
				t.Fatalf("request order changed between reads at position %d", j)
			}
		}
	}
	for j := 1; j < len(first); j++ {
		if first[j].ReceivedAt.Before(first[j-1].ReceivedAt) {
			t.Fatal("requests are not ordered oldest first")
		}
	}

	// Approved transfers beyond the limit wait for a slot, then all complete.
	for _, id := range ids {
		accept(t, receiver, id)
	}
	eventually(t, "all transfers to complete", func() bool {
		for _, id := range ids {
			if status(sender, id) != "completed" || status(receiver, id) != "completed" {
				return false
			}
		}
		return true
	})
	_ = data
}

func TestClearHistoryRemovesFinishedTransfersEverywhere(t *testing.T) {
	sender, receiver := pairedServices(t)
	path, _ := bigFile(t)
	id, err := sender.SendFiles(receiver.securityMgr.GetIdentity().DeviceID, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	accept(t, receiver, id)
	eventually(t, "completion", func() bool {
		return status(sender, id) == "completed" && status(receiver, id) == "completed"
	})
	for _, s := range []*Service{sender, receiver} {
		if err := s.ClearHistory(); err != nil {
			t.Fatal(err)
		}
		for _, tr := range s.GetActiveTransfers() {
			if tr.ID == id {
				t.Fatal("cleared transfer still listed")
			}
		}
		if status(s, id) != "" {
			t.Fatal("cleared transfer still in the database")
		}
	}
	// The received file itself is never touched.
	if len(receivedFile(t, receiver, "big.bin")) == 0 {
		t.Fatal("received file was removed")
	}
}

func TestHistoryRetentionSettingIsValidatedAndApplied(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateSetting("history_retention_days", "12"); err == nil {
		t.Fatal("expected an invalid retention value to be refused")
	}
	if err := s.transferStore.CreateTransfer(storage.TransferRecord{TransferID: "old", SenderID: "a", ReceiverID: "b",
		Direction: "send", Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	when := time.Now().UTC().Add(-40 * 24 * time.Hour).Format("2006-01-02 15:04:05")
	if _, err := s.db.DB().Exec(`UPDATE transfers SET created_at = ?, completed_at = ? WHERE transfer_id = 'old'`, when, when); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSetting("history_retention_days", "30"); err != nil {
		t.Fatal(err)
	}
	if status(s, "old") != "" {
		t.Fatal("old transfer should have been removed when retention was set")
	}
}

// ---- pairing invites ----

// captureEvents records every event of the given name that s emits.
func captureEvents(s *Service, name string) func() []map[string]any {
	var mu sync.Mutex
	var got []map[string]any
	s.eventHook = func(n string, data any) {
		if m, ok := data.(map[string]any); ok && n == name {
			mu.Lock()
			got = append(got, m)
			mu.Unlock()
		}
	}
	return func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string]any(nil), got...)
	}
}

// pairingWith reports who s is currently pairing with, under the lock the service uses.
func pairingWith(s *Service) string {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	return s.pairPeer
}

func idOf(s *Service) string { return s.securityMgr.GetIdentity().DeviceID }

func TestPairInviteOpensTheDialogAndPairing(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b)
	announce(b, a)
	invites := captureEvents(b, "peer:pair_invite")

	res, err := a.StartPairing(idOf(b))
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "B to get the invite", func() bool { return len(invites()) == 1 })
	inv := invites()[0]
	if inv["peer_id"] != idOf(a) || inv["peer_name"] != "peer" || inv["expires_at"] != res["expires_at"] {
		t.Fatalf("unexpected invite event: %v", inv)
	}
	if _, leaked := inv["code"]; leaked {
		t.Fatal("the invite leaked the code")
	}
	if _, err := b.InitiatePairing(idOf(a), "00000000"); err == nil {
		t.Fatal("a wrong code paired")
	}
	res, err = a.StartPairing(idOf(b)) // a fresh code, as after an expiry
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.InitiatePairing(idOf(a), res["code"].(string)); err != nil {
		t.Fatalf("pairing with the invited code: %v", err)
	}
	eventually(t, "both to trust each other", func() bool { return a.deviceStore.IsTrusted(idOf(b)) && b.deviceStore.IsTrusted(idOf(a)) })
	for name, s := range map[string]*Service{"a": a, "b": b} {
		if pairingWith(s) != "" {
			t.Fatalf("%s still thinks it is pairing with %q after success", name, pairingWith(s))
		}
	}
}

func TestSecondInviteIsAnsweredBusyAndItsCodeCancelled(t *testing.T) {
	a, b, c := newTestService(t), newTestService(t), newTestService(t)
	announce(a, b)
	announce(b, a)
	announce(c, b)
	announce(b, c)
	invites := captureEvents(b, "peer:pair_invite")

	if _, err := a.StartPairing(idOf(b)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "B to show A's invite", func() bool { return len(invites()) == 1 })

	_, err := c.StartPairing(idOf(b))
	if err == nil || !strings.Contains(err.Error(), "pairing with another device right now") {
		t.Fatalf("want a busy message, got %v", err)
	}
	if pairingWith(c) != "" {
		t.Fatal("C kept a pairing in progress after being told busy")
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(invites()); n != 1 {
		t.Fatalf("B's dialog was replaced: %d invite events", n)
	}
	// C's code is gone: nothing can pair with it.
	if _, err := b.InitiatePairing(idOf(c), "12345678"); err == nil {
		t.Fatal("pairing worked against a cancelled code")
	}
}

func TestDismissedInviteIsAnsweredDeclinedWhileBlockedAndNoCodeKept(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b)
	announce(b, a)
	invites := captureEvents(b, "peer:pair_invite")

	if _, err := a.StartPairing(idOf(b)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "B to show the invite", func() bool { return len(invites()) == 1 })
	b.DeclinePairing(idOf(a)) // the user pressed Cancel on B

	_, err := a.StartPairing(idOf(b)) // A's code expires and it tries again
	if err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatalf("want a declined message, got %v", err)
	}
	if pairingWith(a) != "" {
		t.Fatal("A kept a pairing in progress after being declined")
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(invites()); n != 1 {
		t.Fatalf("the dismissed dialog came back: %d invite events", n)
	}
}

func TestInviteFromADeviceThisComputerDoesNotSeeIsRefused(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b) // A can see B, but B has never seen A
	invites := captureEvents(b, "peer:pair_invite")
	_, err := a.StartPairing(idOf(b))
	if err == nil || !strings.Contains(err.Error(), "does not recognise") {
		t.Fatalf("want an 'unknown device' message, got %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(invites()); n != 0 {
		t.Fatalf("an undiscovered device opened a dialog (%d events)", n)
	}
}

func TestInviteFromTheWrongAddressIsRefused(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b)
	// B knows A, but at a different address than the one A connects from.
	b.discoveryEng.GetRegistry().Upsert(discovery.PeerEndpoint{
		DeviceID: idOf(a), DeviceName: "peer", Addresses: []net.IP{net.ParseIP("10.9.9.9")}, Port: 1, LastSeen: time.Now(),
	})
	invites := captureEvents(b, "peer:pair_invite")
	if _, err := a.StartPairing(idOf(b)); err == nil {
		t.Fatal("an invite from an address the device never announced was accepted")
	}
	if n := len(invites()); n != 0 {
		t.Fatalf("%d dialogs opened", n)
	}
}

func TestInviteWithAnotherDevicesFingerprintIsIgnored(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b)
	announce(b, a)
	invites := captureEvents(b, "peer:pair_invite")

	peer, _ := a.discoveryEng.GetRegistry().Get(idOf(b))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, _, err := a.connectToPeer(ctx, peer.Addresses, peer.Port, a.networkMgr.GetSelectedAdapter().IPv6IfIndex)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	tlsCfg, _ := a.securityMgr.GetTLSConfig(false)
	if err := sess.UpgradeToTLS(ctx, tlsCfg, false); err != nil {
		t.Fatal(err)
	}
	if err := a.exchangeHelloClient(sess); err != nil {
		t.Fatal(err)
	}
	f, _ := protocol.NewJSONFrame(protocol.MsgPairInvite, "", protocol.PairInviteMessage{
		DeviceID: idOf(a), DeviceName: "Boss PC", Fingerprint: "someone-elses-fingerprint", ExpiresAt: time.Now().Add(time.Minute).Format(time.RFC3339),
	})
	_ = sess.Send(f)
	time.Sleep(300 * time.Millisecond)
	if n := len(invites()); n != 0 {
		t.Fatalf("a forged invite opened %d dialogs", n)
	}
}

func TestOnlyOnePairingAtATimeAndSameDeviceCanRefresh(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b)
	announce(b, a)
	invites := captureEvents(b, "peer:pair_invite")

	if _, err := a.StartPairing(idOf(b)); err != nil {
		t.Fatal(err)
	}
	// A regenerating its code for the same device is fine and refreshes B's dialog.
	if _, err := a.StartPairing(idOf(b)); err != nil {
		t.Fatalf("regenerating for the same device failed: %v", err)
	}
	eventually(t, "two invite events", func() bool { return len(invites()) == 2 })
	// B is entering A's code, so it cannot start its own pairing with A at the same time.
	if _, err := b.StartPairing(idOf(a)); err == nil {
		t.Fatal("both computers ended up showing a code to each other")
	}
}

func TestCancelPairingInvalidatesTheCodeAndForgetsThePairing(t *testing.T) {
	a, b := newTestService(t), newTestService(t)
	announce(a, b)
	announce(b, a)
	res, err := a.StartPairing(idOf(b))
	if err != nil {
		t.Fatal(err)
	}
	a.CancelPairing()
	if pairingWith(a) != "" {
		t.Fatal("pairing still in progress after cancel")
	}
	if _, err := b.InitiatePairing(idOf(a), res["code"].(string)); err == nil {
		t.Fatal("a cancelled code still paired")
	}
}

func TestHasAddressIgnoresIPv6Zone(t *testing.T) {
	addrs := []net.IP{net.ParseIP("fe80::1"), net.ParseIP("192.168.1.5")}
	for host, want := range map[string]bool{"fe80::1%Ethernet 2": true, "fe80::1": true, "192.168.1.5": true, "fe80::2": false, "nonsense": false} {
		if got := hasAddress(addrs, host); got != want {
			t.Errorf("hasAddress(%q) = %v, want %v", host, got, want)
		}
	}
}
