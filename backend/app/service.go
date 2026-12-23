package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"ethershare/backend/connection"
	"ethershare/backend/discovery"
	"ethershare/backend/files"
	"ethershare/backend/network"
	winplatform "ethershare/backend/platform/windows"
	"ethershare/backend/protocol"
	"ethershare/backend/security"
	"ethershare/backend/storage"
	"ethershare/backend/transfer"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// IncomingRequest represents a pending incoming transfer awaiting user approval.
type IncomingRequest struct {
	TransferID string    `json:"transfer_id"`
	SenderID   string    `json:"sender_id"`
	SenderName string    `json:"sender_name"`
	Trusted    bool      `json:"trusted"`
	FileCount  int       `json:"file_count"`
	TotalSize  int64     `json:"total_size"`
	FileNames  []string  `json:"file_names"`
	ReceivedAt time.Time `json:"received_at"`
	offer      *protocol.FileOfferMessage
	session    *connection.Session
	decisionCh chan bool
}

// DiagnosticInfo aggregates network, discovery, listener, and firewall diagnostics (Section 11.1).
type DiagnosticInfo struct {
	DeviceID        string                           `json:"device_id"`
	DeviceName      string                           `json:"device_name"`
	Fingerprint     string                           `json:"fingerprint"`
	NetworkStatus   network.NetworkStatus            `json:"network_status"`
	DiscoveryStatus discovery.DiscoveryStatus        `json:"discovery_status"`
	ListenerAddr    string                           `json:"listener_addr"`
	ListenerPort    int                              `json:"listener_port"`
	FirewallRules   []winplatform.FirewallRuleStatus `json:"firewall_rules"`
	RecentErrors    []string                         `json:"recent_errors"`
	ProtocolVersion uint16                           `json:"protocol_version"`
	AppVersion      string                           `json:"app_version"`
}

// SelectedFileInfo describes a user-selected file or folder for the Send UI.
type SelectedFileInfo struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

// DesktopNotificationSender is implemented by the Wails native notification service.
type DesktopNotificationSender interface {
	SendNotification(notifications.NotificationOptions) error
}

// Service is the Wails-bound Application Service Layer.
type Service struct {
	app           *application.App
	notifications DesktopNotificationSender
	logger        *slog.Logger
	dataDir       string
	ctx           context.Context
	cancel        context.CancelFunc

	db            *storage.Database
	deviceStore   *storage.DeviceStore
	transferStore *storage.TransferStore
	settingsStore *storage.SettingsStore

	networkMgr    *network.Manager
	discoveryEng  *discovery.Engine
	connMgr       *connection.Manager
	securityMgr   *security.Manager
	transferQueue *transfer.Queue
	sendSem       chan struct{}

	mu             sync.RWMutex
	incomingReqs   map[string]*IncomingRequest
	activeCancels  map[string]context.CancelFunc
	activeSessions map[string]*connection.Session
	activeRunIDs   map[string]uint64
	runSequence    uint64
	pausedIDs      map[string]bool
	resumeRequests map[string]time.Time // receive-side resumes we asked the sender for
	pausedRunIDs   map[string]uint64
	outboundJobs   map[string]*outboundJob
	inboundRuns    map[string]*inboundRun
	runDone        map[string]chan struct{}    // closed when the latest outbound run of a transfer has fully ended
	sendDelay      time.Duration               // tests only: pause this long after every 4 MiB sent
	eventHook      func(name string, data any) // tests only: sees every emitted event
	pairMu         sync.Mutex
	pairPeer       string               // device this computer is pairing with right now
	pairMode       string               // "show" (we display the code) or "enter" (the user types it)
	pairUntil      time.Time            // when the current pairing attempt lapses
	pairDeclined   map[string]time.Time // devices whose invites the user dismissed, until when
	noCancelNotice bool                 // tests only: do not tell the peer about a cancel (simulates it being unreachable)
	recentErrors   []string
}

// inboundRun is an incoming transfer that is currently streaming.
type inboundRun struct {
	session *connection.Session
	stop    error // set when this side asks the sender to pause or cancel; guarded by Service.mu
	// finishing is set once the sender's final frame is being processed: from then on the
	// transfer completes and can no longer be paused or cancelled. Guarded by Service.mu.
	finishing bool
}

var errTransferFinishing = errors.New("the transfer is finishing and can no longer be paused or cancelled")

const (
	handshakeTimeout = 30 * time.Second // silence allowed before an offer or during pairing
	approvalTimeout  = 30 * time.Minute // how long an incoming offer waits for the user
	transferIdle     = 2 * time.Minute  // silence allowed while receiving; no limit on total time
)

// stopGrace is how long the sender has to act on a pause or cancel before the receiver hangs up.
const stopGrace = 5 * time.Second

type outboundJob struct {
	transfer *transfer.Transfer
	peer     discovery.PeerEndpoint
	manifest *files.Manifest
}

// NewService creates the EtherShare Application Service.
func NewService(logger *slog.Logger, sender DesktopNotificationSender) (*Service, error) {
	if logger == nil {
		logger = slog.Default()
	}

	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	dataDir := filepath.Join(cfgDir, "EtherShare")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create app data dir: %w", err)
	}

	db, err := storage.NewDatabase(filepath.Join(dataDir, "ethershare.db"), logger)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate("migrations"); err != nil {
		_ = db.Close()
		return nil, err
	}

	deviceStore := storage.NewDeviceStore(db)
	transferStore := storage.NewTransferStore(db)
	if err := transferStore.InterruptOpenTransfers(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("recover interrupted transfers: %w", err)
	}
	settingsStore := storage.NewSettingsStore(db)

	keyStore, err := winplatform.NewDPAPIKeyStore(filepath.Join(dataDir, "keys"))
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	secMgr, err := security.NewManager(dataDir, settingsStore.GetDeviceName(), keyStore, nil, logger)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	// Load persisted trusted peers into security trust store
	if trusted, err := deviceStore.GetTrustedDevices(); err == nil {
		for _, td := range trusted {
			_ = secMgr.AddTrustedPeer(security.TrustedPeer{
				DeviceID:    td.DeviceID,
				DeviceName:  td.DeviceName,
				Fingerprint: td.Fingerprint,
				TrustedAt:   td.TrustedAt,
			})
		}
	}

	// Retain partial files for interrupted incoming transfers so Retry can resume them.
	resumableIDs, err := transferStore.ResumableReceiveIDs()
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("load resumable transfers: %w", err)
	}
	if err := files.CleanupOrphans(filepath.Join(dataDir, "tmp"), resumableIDs...); err != nil {
		logger.Warn("failed to clean orphaned transfer files", "error", err)
	}

	netMgr := network.NewManager(network.NewAdapterEnumerator(), logger)
	connMgr := connection.NewManager(logger)
	id := secMgr.GetIdentity()
	discEng := discovery.NewEngine(id.DeviceID, id.DisplayName, discovery.TransferPort, logger)
	maxConcurrent := settingsStore.GetMaxConcurrentTransfers()
	if maxConcurrent <= 0 {
		maxConcurrent = 2
	}
	queue := transfer.NewQueue(maxConcurrent, logger)

	svc := &Service{
		logger:         logger.With("component", "app.service"),
		notifications:  sender,
		dataDir:        dataDir,
		db:             db,
		deviceStore:    deviceStore,
		transferStore:  transferStore,
		settingsStore:  settingsStore,
		networkMgr:     netMgr,
		discoveryEng:   discEng,
		connMgr:        connMgr,
		securityMgr:    secMgr,
		transferQueue:  queue,
		sendSem:        make(chan struct{}, maxConcurrent),
		incomingReqs:   make(map[string]*IncomingRequest),
		activeCancels:  make(map[string]context.CancelFunc),
		activeSessions: make(map[string]*connection.Session),
		activeRunIDs:   make(map[string]uint64),
		pausedIDs:      make(map[string]bool),
		pausedRunIDs:   make(map[string]uint64),
		outboundJobs:   make(map[string]*outboundJob),
		inboundRuns:    make(map[string]*inboundRun),
		runDone:        make(map[string]chan struct{}),
	}

	return svc, nil
}

// SetApp attaches the Wails application instance for dialogs and event emission.
func (s *Service) SetApp(app *application.App) {
	s.app = app
}

// Startup initializes networking, discovery, and the TCP listener.
func (s *Service) Startup(ctx context.Context) error {
	s.ctx, s.cancel = context.WithCancel(ctx)
	go s.runHistoryRetention(s.ctx)

	if err := s.networkMgr.Initialize(s.ctx); err != nil {
		s.recordError(err.Error())
	}

	s.networkMgr.OnInterfaceEvent(func(ev network.InterfaceEvent) {
		s.emitEvent("network:status_changed", s.GetNetworkStatus())
		if ev.Type == network.EventConnected || ev.Type == network.EventAddressChanged {
			s.restartNetworking()
		} else if ev.Type == network.EventDisconnected {
			s.emitEvent("network:cable_disconnected", ev)
		}
	})

	s.discoveryEng.OnPeerEvent(func(event string, peer discovery.PeerEndpoint) {
		peer.Trusted = s.deviceStore.IsTrusted(peer.DeviceID)
		if event == "added" || event == "updated" {
			_ = s.deviceStore.UpsertDevice(storage.Device{
				DeviceID:   peer.DeviceID,
				DeviceName: peer.DeviceName,
				LastSeen:   peer.LastSeen,
			})
		}
		s.emitEvent("peer:"+event, peer)
	})

	s.connMgr.OnNewSession(func(sess *connection.Session) {
		s.handleInboundSession(sess)
	})

	s.restartNetworking()
	return nil
}

// Shutdown gracefully stops discovery, connections, network monitoring, and SQLite.
func (s *Service) Shutdown() {
	if s.cancel != nil {
		s.cancel()
	}
	_ = s.discoveryEng.Stop()
	_ = s.connMgr.Stop()
	s.networkMgr.Stop()
	_ = s.db.Close()
}

func (s *Service) restartNetworking() {
	_ = s.discoveryEng.Stop()
	_ = s.connMgr.Stop()

	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil || !adapter.MediaConnected {
		return
	}

	bindIP, _ := network.GetPreferredAddress(*adapter)
	bindStr := ""
	if bindIP != nil {
		if network.IsIPv6LinkLocal(bindIP) && adapter.IPv6IfIndex > 0 {
			bindStr = fmt.Sprintf("%s%%%d", bindIP.String(), adapter.IPv6IfIndex)
		} else {
			bindStr = bindIP.String()
		}
	}

	if bindStr != "" {
		if err := s.connMgr.Start(s.ctx, bindStr, discovery.TransferPort); err != nil {
			s.recordError("TCP listener: " + err.Error())
		} else if actualPort := s.connMgr.ListeningPort(); actualPort > 0 {
			s.discoveryEng.SetTCPPort(actualPort)
		}
	}

	if err := s.discoveryEng.Start(s.ctx, adapter.IPv4LinkLocal, adapter.IPv6LinkLocal, adapter.InterfaceIndex, adapter.IPv6IfIndex); err != nil {
		s.recordError("Discovery: " + err.Error())
	}
}

// --- Bound Methods Exposed to Frontend ---

func (s *Service) GetNetworkStatus() network.NetworkStatus {
	return s.networkMgr.GetStatus()
}

func (s *Service) GetPeers() []discovery.PeerEndpoint {
	peers := s.discoveryEng.GetPeers()
	for i := range peers {
		peers[i].Trusted = s.deviceStore.IsTrusted(peers[i].DeviceID)
	}
	return peers
}

// HandleDroppedFiles stats native OS paths dropped onto the window and pushes them to the UI.
func (s *Service) HandleDroppedFiles(paths []string) {
	items := statSelectedPaths(paths)
	if len(items) > 0 {
		s.emitEvent("files:dropped", items)
	}
}

func (s *Service) SelectFiles() ([]SelectedFileInfo, error) {
	if s.app == nil {
		return nil, fmt.Errorf("application not initialized")
	}
	paths, err := s.app.Dialog.OpenFile().
		SetTitle("Choose files to send").
		CanChooseFiles(true).
		CanChooseDirectories(false).
		PromptForMultipleSelection()
	if err != nil {
		return nil, err
	}
	return statSelectedPaths(paths), nil
}

func (s *Service) SelectFolder() ([]SelectedFileInfo, error) {
	if s.app == nil {
		return nil, fmt.Errorf("application not initialized")
	}
	path, err := s.app.Dialog.OpenFile().
		SetTitle("Choose folder to send").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	return statSelectedPaths([]string{path}), nil
}

func (s *Service) SelectReceiveFolder() (string, error) {
	if s.app == nil {
		return "", fmt.Errorf("application not initialized")
	}
	path, err := s.app.Dialog.OpenFile().
		SetTitle("Choose receive folder").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return "", err
	}
	_ = s.settingsStore.Set("receive_directory", path)
	return path, nil
}

func (s *Service) SendFiles(peerID string, paths []string) (string, error) {
	peer, ok := s.discoveryEng.GetRegistry().Get(peerID)
	if !ok || len(peer.Addresses) == 0 {
		return "", fmt.Errorf("peer %s is not currently available", peerID)
	}
	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		return "", network.ErrNoEthernetAdapter
	}

	id := s.securityMgr.GetIdentity()
	// Planning only reads names and sizes, so bad selections (symlinks, too many files,
	// too large) are still reported right away; hashing runs in the background.
	manifest, err := files.PlanManifest(id.DeviceID, id.DisplayName, paths)
	if err != nil {
		return "", err
	}

	t := &transfer.Transfer{
		ID:         manifest.TransferID,
		PeerID:     peer.DeviceID,
		PeerName:   peer.DeviceName,
		Direction:  "send",
		TotalBytes: manifest.TotalSize,
		State:      transfer.StatePreparing,
		StartedAt:  time.Now(),
	}
	if err := s.transferQueue.Add(t); err != nil {
		return "", err
	}
	prepCtx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.activeCancels[t.ID] = cancel
	s.mu.Unlock()

	go s.prepareAndStart(prepCtx, cancel, t, *peer, manifest, id.DeviceID)
	return t.ID, nil
}

// prepareAndStart hashes the selection (the slow part for big folders), then persists
// and starts the transfer. A cancel during hashing stops it without sending anything.
func (s *Service) prepareAndStart(ctx context.Context, cancel context.CancelFunc, t *transfer.Transfer, peer discovery.PeerEndpoint, manifest *files.Manifest, senderID string) {
	release := func() {
		s.mu.Lock()
		delete(s.activeCancels, t.ID)
		s.mu.Unlock()
		cancel()
	}
	var lastEmit time.Time
	err := manifest.ComputeHashes(ctx, func(hashed int64) {
		if time.Since(lastEmit) < 200*time.Millisecond {
			return
		}
		lastEmit = time.Now()
		s.transferQueue.UpdateProgress(transfer.TransferProgress{TransferID: t.ID, BytesTransferred: hashed, TotalBytes: manifest.TotalSize})
		s.emitEvent("transfer:progress", map[string]any{"transfer_id": t.ID, "state": string(transfer.StatePreparing), "bytes_transferred": hashed, "total_bytes": manifest.TotalSize, "percentage": preparePercent(hashed, manifest.TotalSize)})
	})
	if err != nil {
		release()
		if state, _ := s.transferQueue.State(t.ID); state == transfer.StateCancelled || ctx.Err() != nil {
			_ = s.transferQueue.Cancel(t.ID)
			s.emitEvent("transfer:cancelled", map[string]string{"transfer_id": t.ID})
			return
		}
		_ = s.transferQueue.UpdateState(t.ID, transfer.StateFailed, err.Error())
		s.emitEvent("transfer:error", map[string]string{"transfer_id": t.ID, "error": err.Error()})
		return
	}
	// Cancelled in the instant hashing finished.
	if state, _ := s.transferQueue.State(t.ID); state == transfer.StateCancelled {
		release()
		return
	}

	// Duplicate same-name files may have been dropped; reflect the final manifest.
	t.TotalBytes = manifest.TotalSize
	t.Files = t.Files[:0]
	for _, mf := range manifest.Files {
		t.Files = append(t.Files, transfer.TransferFile{
			ID:           mf.FileID,
			Name:         filepath.Base(mf.RelativePath),
			RelativePath: mf.RelativePath,
			SourcePath:   manifest.SourcePaths[mf.FileID],
			Size:         mf.SizeBytes,
			SHA256:       mf.SHA256,
			State:        transfer.StatePending,
		})
	}
	fileRecords := make([]storage.TransferFileRecord, 0, len(t.Files))
	for _, tf := range t.Files {
		fileRecords = append(fileRecords, storage.TransferFileRecord{FileID: tf.ID, TransferID: t.ID, FileName: tf.Name, RelativePath: tf.RelativePath, SourcePath: tf.SourcePath, FileSize: tf.Size, SHA256: tf.SHA256, Status: string(transfer.StatePending)})
	}
	if err := s.transferStore.StartTransfer(storage.TransferRecord{TransferID: t.ID, SenderID: senderID, ReceiverID: peer.DeviceID, Direction: "send", TotalBytes: t.TotalBytes, FileCount: len(t.Files), Status: string(transfer.StatePending)}, fileRecords); err != nil {
		release()
		_ = s.transferQueue.UpdateState(t.ID, transfer.StateFailed, "save transfer before sending: "+err.Error())
		s.emitEvent("transfer:error", map[string]string{"transfer_id": t.ID, "error": err.Error()})
		return
	}
	// Replace the placeholder with the final transfer (files, totals) in one step.
	t.State = transfer.StateQueued
	if !s.transferQueue.Promote(t) {
		// Cancelled while the record was being saved.
		release()
		_ = s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StateCancelled), 0)
		return
	}

	job := &outboundJob{transfer: t, peer: peer, manifest: manifest}
	s.mu.Lock()
	s.outboundJobs[t.ID] = job
	delete(s.activeCancels, t.ID)
	s.mu.Unlock()
	cancel()
	s.emitEvent("transfer:updated", map[string]string{"transfer_id": t.ID})

	s.executeOutboundTransfer(t, peer, manifest)
}

func (s *Service) executeOutboundTransfer(t *transfer.Transfer, peer discovery.PeerEndpoint, manifest *files.Manifest) {
	if state, ok := s.transferQueue.State(t.ID); ok && state == transfer.StatePaused {
		return
	}
	// A paused run may still be winding down; two runs must never share a transfer.
	done := make(chan struct{})
	s.mu.Lock()
	prev := s.runDone[t.ID]
	s.runDone[t.ID] = done
	s.mu.Unlock()
	defer func() {
		close(done)
		s.mu.Lock()
		if s.runDone[t.ID] == done {
			delete(s.runDone, t.ID)
		}
		s.mu.Unlock()
	}()
	if prev != nil {
		select {
		case <-prev:
		case <-s.ctx.Done():
			return
		}
		if state, ok := s.transferQueue.State(t.ID); ok && state == transfer.StatePaused {
			return
		}
	}
	txCtx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.runSequence++
	runID := s.runSequence
	s.activeRunIDs[t.ID] = runID
	if pausedRun, ok := s.pausedRunIDs[t.ID]; ok && pausedRun < runID {
		delete(s.pausedRunIDs, t.ID)
		delete(s.pausedIDs, t.ID)

	}
	s.activeCancels[t.ID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.activeRunIDs[t.ID] == runID {
			delete(s.activeCancels, t.ID)
			delete(s.activeSessions, t.ID)
			delete(s.activeRunIDs, t.ID)
		}
		s.mu.Unlock()
		cancel()
	}()

	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		s.failTransfer(t.ID, network.ErrNoEthernetAdapter.Error())
		return
	}

	sess, _, err := s.connectToPeer(txCtx, peer.Addresses, peer.Port, adapter.IPv6IfIndex)
	if err != nil {
		s.handleOutboundInterruption(t.ID, runID, err)
		return
	}
	stopClose := context.AfterFunc(txCtx, func() { _ = sess.Close() })
	defer stopClose()
	defer sess.Close()

	tlsCfg, err := s.securityMgr.GetTLSConfigForPeer(peer.DeviceID)
	if err != nil {
		s.failTransfer(t.ID, err.Error())
		return
	}
	if err := sess.UpgradeToTLS(txCtx, tlsCfg, false); err != nil {
		s.handleOutboundInterruption(t.ID, runID, fmt.Errorf("TLS handshake failed: %w", err))
		return
	}

	// LFTP HELLO / protocol version exchange
	if err := s.exchangeHelloClient(sess); err != nil {
		s.failTransfer(t.ID, err.Error())
		return
	}

	offer := protocol.FileOfferMessage{
		TransferID:      manifest.TransferID,
		SenderID:        manifest.SenderID,
		SenderName:      manifest.SenderName,
		ProtocolVersion: manifest.ProtocolVersion,
		Files:           manifest.Files,
		TotalSize:       manifest.TotalSize,
	}
	offerFrame, err := protocol.NewJSONFrame(protocol.MsgFileOffer, t.ID, offer)
	if err != nil {
		s.failTransfer(t.ID, err.Error())
		return
	}
	if err := sess.Send(offerFrame); err != nil {
		s.handleOutboundInterruption(t.ID, runID, err)
		return
	}

	resp, err := sess.Receive()
	if err != nil {
		s.handleOutboundInterruption(t.ID, runID, err)
		return
	}
	if resp.MsgType == protocol.MsgFileReject {
		var rejMsg protocol.TransferStatusMessage
		_ = json.Unmarshal(resp.Payload, &rejMsg)
		reason := "Transfer declined by receiver"
		if rejMsg.ErrorMessage != "" {
			reason = rejMsg.ErrorMessage
		}
		if rejMsg.Status == string(transfer.StateCancelled) {
			s.stoppedByReceiver(t.ID, runID, transfer.StateCancelled)
			return
		}
		s.failTransfer(t.ID, reason)
		return
	}
	if resp.MsgType != protocol.MsgFileAccept {
		s.failTransfer(t.ID, "Unexpected response from peer")
		return
	}

	var acceptMsg protocol.FileAcceptMessage
	_ = json.Unmarshal(resp.Payload, &acceptMsg)
	s.mu.Lock()
	if s.activeRunIDs[t.ID] == runID {
		s.activeSessions[t.ID] = sess
	}
	s.mu.Unlock()

	// Offers are sent without holding a slot, so every pending request reaches
	// the receiver. The configured limit applies to transfers actually moving
	// data, so the slot is taken once the receiver has approved.
	select {
	case s.sendSem <- struct{}{}:
	default:
		// Approved but queued behind running transfers: keep the receiver's idle
		// timer from expiring while we wait.
		hbCtx, stopHB := context.WithCancel(txCtx)
		sess.StartHeartbeat(hbCtx, 15*time.Second)
		select {
		case s.sendSem <- struct{}{}:
			stopHB()
		case <-txCtx.Done():
			stopHB()
			s.handleOutboundInterruption(t.ID, runID, txCtx.Err())
			return
		}
	}
	defer func() { <-s.sendSem }()

	_ = s.transferQueue.UpdateState(t.ID, transfer.StateActive, "")
	_ = s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StateActive), 0)

	progressCh := make(chan transfer.TransferProgress, 32)
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		for p := range progressCh {
			s.forwardProgress(p)
		}
	}()

	// The receiver can pause or cancel at any time, so read while sending.
	replyCh := make(chan receiverReply, 1)
	go func() {
		reply := readReceiverReply(sess)
		switch {
		case reply.frame == nil:
		case reply.frame.MsgType == protocol.MsgTransferPause:
			s.stoppedByReceiver(t.ID, runID, transfer.StatePaused)
			cancel()
		case reply.frame.MsgType == protocol.MsgTransferCancel:
			s.stoppedByReceiver(t.ID, runID, transfer.StateCancelled)
			cancel()
		}
		replyCh <- reply
	}()

	sender := transfer.NewSender(s.settingsStore.GetChunkSize(), s.logger)
	sendErr := sender.SendSession(txCtx, s.throttled(sess), t, acceptMsg.ResumeOffsets, progressCh)
	close(progressCh)
	<-progressDone

	var reply receiverReply
	if sendErr == nil {
		reply = <-replyCh
	} else {
		// A failed write may be the receiver hanging up; give its explanation a moment to arrive.
		select {
		case reply = <-replyCh:
		case <-time.After(time.Second):
		}
	}

	switch {
	case reply.frame != nil && reply.frame.MsgType == protocol.MsgTransferError:
		var errMsg protocol.TransferStatusMessage
		_ = json.Unmarshal(reply.frame.Payload, &errMsg)
		msg := errMsg.ErrorMessage
		if msg == "" {
			msg = "receiver verification failed"
		}
		s.failTransfer(t.ID, msg)
		return
	case reply.frame != nil && (reply.frame.MsgType == protocol.MsgTransferPause || reply.frame.MsgType == protocol.MsgTransferCancel):
		return // already recorded by the reader
	case sendErr != nil:
		s.handleOutboundInterruption(t.ID, runID, sendErr)
		return
	case reply.err != nil:
		s.handleOutboundInterruption(t.ID, runID, fmt.Errorf("missing receiver verification ack: %w", reply.err))
		return
	case reply.frame.MsgType != protocol.MsgTransferComplete:
		s.failTransfer(t.ID, "unexpected completion response from receiver")
		return
	}

	s.mu.Lock()
	delete(s.outboundJobs, t.ID)
	delete(s.pausedIDs, t.ID)
	delete(s.pausedRunIDs, t.ID)
	s.mu.Unlock()

	_ = s.transferQueue.UpdateState(t.ID, transfer.StateCompleted, "")
	_ = s.transferStore.CompleteTransfer(t.ID)
	s.emitEvent("transfer:complete", t)
	s.notifyDesktop("Transfer complete", fmt.Sprintf("Files sent to %s.", t.PeerName))
}

func (s *Service) handleInboundSession(sess *connection.Session) {
	defer sess.Close()
	ctx, cancel := context.WithTimeout(s.ctx, handshakeTimeout)
	defer cancel()

	tlsCfg, err := s.securityMgr.GetTLSConfig(false)
	if err != nil {
		return
	}
	if err := sess.UpgradeToTLS(ctx, tlsCfg, true); err != nil {
		s.logger.Debug("inbound TLS upgrade failed", "error", err)
		return
	}

	for {
		if err := sess.Conn().SetReadDeadline(time.Now().Add(handshakeTimeout)); err != nil {
			return
		}
		frame, err := sess.Receive()
		if err != nil {
			return
		}

		switch frame.MsgType {
		case protocol.MsgHello:
			if err := s.handleHelloServer(sess, frame); err != nil {
				s.logger.Warn("incompatible peer protocol", "error", err)
				return
			}
			continue

		case protocol.MsgPairInvite:
			certFP, fpErr := sess.PeerCertFingerprint()
			if fpErr != nil {
				s.logger.Warn("pair invite rejected: missing TLS peer certificate", "error", fpErr)
				return
			}
			var invite protocol.PairInviteMessage
			if err := json.Unmarshal(frame.Payload, &invite); err != nil {
				return
			}
			if invite.DeviceID == "" || invite.Fingerprint == "" || invite.Fingerprint != certFP {
				s.logger.Warn("pair invite rejected: certificate fingerprint mismatch")
				return
			}
			replyInvite := func(status string) {
				if f, err := protocol.NewJSONFrame(protocol.MsgPairInvite, "", protocol.PairInviteReply{Status: status}); err == nil {
					_ = sess.Send(f)
				}
			}
			// Only a device this computer currently sees, connecting from the address it
			// announced, may open the dialog. The name shown is the one from the device list.
			peer, known := s.discoveryEng.GetRegistry().Get(invite.DeviceID)
			if !known || !hasAddress(peer.Addresses, remoteHostWithoutPort(sess.Conn().RemoteAddr().String())) {
				s.logger.Warn("pair invite ignored: sender is not a discovered device at that address", "device", invite.DeviceID)
				replyInvite(protocol.PairInviteUnknown)
				return
			}
			until := time.Now().Add(2 * time.Minute)
			if exp, err := time.Parse(time.RFC3339, invite.ExpiresAt); err == nil && exp.After(time.Now()) && exp.Before(time.Now().Add(10*time.Minute)) {
				until = exp
			}
			if status := s.beginIncomingPairing(peer.DeviceID, until); status != protocol.PairInviteOK {
				replyInvite(status)
				return
			}
			replyInvite(protocol.PairInviteOK)
			s.emitEvent("peer:pair_invite", map[string]any{
				"peer_id":    peer.DeviceID,
				"peer_name":  peer.DeviceName,
				"expires_at": until.Format(time.RFC3339),
			})
			return

		case protocol.MsgPairRequest:
			remoteHost := remoteHostWithoutPort(sess.Conn().RemoteAddr().String())
			certFP, fpErr := sess.PeerCertFingerprint()
			if fpErr != nil {
				s.logger.Warn("pairing rejected: missing TLS peer certificate", "remote", remoteHost, "error", fpErr)
				return
			}
			binding, err := sess.ChannelBinding()
			if err != nil {
				s.logger.Warn("pairing rejected: no TLS channel binding", "remote", remoteHost, "error", err)
				return
			}
			res, err := s.securityMgr.AcceptPairing(sess.Conn(), remoteHost, frame, binding, certFP)
			if err != nil {
				s.logger.Warn("pairing failed", "remote", remoteHost, "error", err)
				return
			}
			_ = s.deviceStore.AddTrustedDevice(res.PeerID, res.PeerName, res.PeerFingerprint)
			s.endPairing()
			s.emitEvent("peer:paired", res)
			return

		case protocol.MsgTransferResume:
			s.handleResumeRequest(sess, frame)
			return

		case protocol.MsgTransferCancel:
			s.handleCancelNotice(sess, frame)
			return

		case protocol.MsgFileOffer:
			certFP, fpErr := sess.PeerCertFingerprint()
			if fpErr != nil || !s.securityMgr.IsTrusted(certFP) {
				s.logger.Warn("rejected file offer from untrusted peer", "error", fpErr)
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, "", protocol.TransferStatusMessage{ErrorMessage: "peer is not paired or trusted"})
				_ = sess.Send(rej)
				return
			}
			trustedPeers, trustErr := s.securityMgr.GetTrustedPeers()
			if trustErr != nil {
				s.logger.Warn("could not load trusted peer identities", "error", trustErr)
				return
			}
			authenticatedID := trustedDeviceIDForFingerprint(trustedPeers, certFP)
			if authenticatedID == "" {
				return
			}
			var offer protocol.FileOfferMessage
			if err := json.Unmarshal(frame.Payload, &offer); err != nil {
				return
			}
			if offer.SenderID != authenticatedID {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "sender identity does not match its trusted certificate"})
				_ = sess.Send(rej)
				return
			}
			if err := files.ValidateManifest(&offer); err != nil {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
					TransferID:   offer.TransferID,
					ErrorMessage: err.Error(),
				})
				_ = sess.Send(rej)
				return
			}

			// A transfer this side cancelled stays cancelled: refuse without prompting.
			if prev, prevErr := s.transferStore.GetTransfer(offer.TransferID); prevErr == nil &&
				prev.Direction == "receive" && prev.SenderID == authenticatedID && prev.Status == string(transfer.StateCancelled) {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
					TransferID:   offer.TransferID,
					Status:       string(transfer.StateCancelled),
					ErrorMessage: "Transfer was cancelled by the receiver",
				})
				_ = sess.Send(rej)
				return
			}

			// Enforce free disk space before accepting offer
			recvDir := s.settingsStore.GetReceiveDirectory()
			if freeBytes, diskErr := winplatform.GetFreeDiskSpace(recvDir); diskErr == nil {
				need := s.bytesStillNeeded(&offer, recvDir)
				if uint64(need) > freeBytes {
					rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
						TransferID:   offer.TransferID,
						ErrorMessage: fmt.Sprintf("insufficient disk space (need %d bytes, %d available)", need, freeBytes),
					})
					_ = sess.Send(rej)
					return
				}
			}

			var names []string
			for i, f := range offer.Files {
				if i >= 5 {
					break
				}
				names = append(names, filepath.Base(f.RelativePath))
			}

			isTrustedSender := s.deviceStore.IsTrusted(offer.SenderID)
			autoAccept := isTrustedSender && s.settingsStore.GetWithDefault("auto_accept_trusted", "0") == "1"

			var accepted bool
			if autoAccept || s.consumeResumeRequest(offer.TransferID, authenticatedID) {
				accepted = true
			} else {
				req := &IncomingRequest{
					TransferID: offer.TransferID,
					SenderID:   offer.SenderID,
					SenderName: offer.SenderName,
					Trusted:    isTrustedSender,
					FileCount:  len(offer.Files),
					TotalSize:  offer.TotalSize,
					FileNames:  names,
					ReceivedAt: time.Now(),
					offer:      &offer,
					session:    sess,
					decisionCh: make(chan bool, 1),
				}

				s.mu.Lock()
				s.incomingReqs[offer.TransferID] = req
				s.mu.Unlock()
				s.emitEvent("transfer:requested", req)
				s.notifyDesktop("Incoming transfer", fmt.Sprintf("%s wants to send %d file(s).", req.SenderName, req.FileCount))

				// The sender sends nothing while it waits for our answer, so any read result
				// means it hung up (cancelled, closed the app, lost the cable).
				gone := make(chan struct{})
				watcherDone := make(chan struct{})
				_ = sess.Conn().SetReadDeadline(time.Time{})
				go func() {
					defer close(watcherDone)
					var b [1]byte
					if _, rerr := sess.Conn().Read(b[:]); rerr == nil || !errors.Is(rerr, os.ErrDeadlineExceeded) {
						close(gone)
					}
				}()

				senderGone := false
				select {
				case accepted = <-req.decisionCh:
				case <-gone:
					senderGone = true
				case <-time.After(approvalTimeout):
					accepted = false
				case <-s.ctx.Done():
					accepted = false
				}
				// Stop the watcher before the connection is used again.
				_ = sess.Conn().SetReadDeadline(time.Now())
				<-watcherDone
				_ = sess.Conn().SetReadDeadline(time.Time{})

				s.mu.Lock()
				delete(s.incomingReqs, offer.TransferID)
				s.mu.Unlock()
				if senderGone {
					s.emitEvent("transfer:request_withdrawn", map[string]string{"transfer_id": offer.TransferID})
					return
				}
			}

			if !accepted {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
					TransferID: offer.TransferID,
					Status:     "rejected",
				})
				_ = sess.Send(rej)
				return
			}

			rc := transfer.NewReceiver(recvDir, filepath.Join(s.dataDir, "tmp"), s.settingsStore.GetOverwritePolicy(), s.logger)
			resumeOffsets := rc.ComputeResumeOffsets(&offer)
			previous, previousErr := s.transferStore.GetTransfer(offer.TransferID)
			var priorFiles []storage.TransferFileRecord
			if previousErr == nil {
				if previous.Direction != "receive" || previous.SenderID != authenticatedID {
					rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "transfer ID is already associated with another transfer"})
					_ = sess.Send(rej)
					return
				}
				priorFiles, err = s.transferStore.GetTransferFiles(offer.TransferID)
				if err != nil {
					rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "could not load previous transfer state"})
					_ = sess.Send(rej)
					return
				}
			} else if previousErr != sql.ErrNoRows {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "could not load transfer history"})
				_ = sess.Send(rej)
				return
			}
			priorByID := make(map[uint32]storage.TransferFileRecord, len(priorFiles))
			for _, old := range priorFiles {
				priorByID[old.FileID] = old
			}
			completedPaths := make(map[uint32]string)
			t := &transfer.Transfer{ID: offer.TransferID, PeerID: authenticatedID, PeerName: offer.SenderName, Direction: "receive", TotalBytes: offer.TotalSize, State: transfer.StateActive, StartedAt: time.Now()}
			fileRecords := make([]storage.TransferFileRecord, 0, len(offer.Files))
			for _, mf := range offer.Files {
				old := priorByID[mf.FileID]
				if len(priorFiles) > 0 && (old.FileID == 0 || old.RelativePath != mf.RelativePath || old.SHA256 != mf.SHA256 || old.FileSize != mf.SizeBytes) {
					rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "retry manifest does not match the previous transfer"})
					_ = sess.Send(rej)
					return
				}
				destPath := ""
				if old.Status == string(transfer.StateCompleted) && old.DestPath != "" {
					info, statErr := os.Stat(old.DestPath)
					if statErr == nil && info.Mode().IsRegular() && info.Size() == mf.SizeBytes {
						if digest, hashErr := files.ComputeSHA256(old.DestPath); hashErr == nil && digest == mf.SHA256 {
							destPath = old.DestPath
							completedPaths[mf.FileID] = destPath
							resumeOffsets[mf.FileID] = mf.SizeBytes
						}
					}
				}
				state := transfer.StatePending
				transferred := int64(0)
				if destPath != "" {
					state = transfer.StateCompleted
					transferred = mf.SizeBytes
				}
				t.Files = append(t.Files, transfer.TransferFile{ID: mf.FileID, Name: filepath.Base(mf.RelativePath), RelativePath: mf.RelativePath, DestPath: destPath, Size: mf.SizeBytes, SHA256: mf.SHA256, TransferredBytes: transferred, State: state})
				fileRecords = append(fileRecords, storage.TransferFileRecord{FileID: mf.FileID, TransferID: t.ID, FileName: filepath.Base(mf.RelativePath), RelativePath: mf.RelativePath, DestPath: destPath, FileSize: mf.SizeBytes, SHA256: mf.SHA256, TransferredBytes: transferred, Status: string(state)})
			}
			id := s.securityMgr.GetIdentity()
			if err := s.transferStore.StartTransfer(storage.TransferRecord{TransferID: t.ID, SenderID: authenticatedID, ReceiverID: id.DeviceID, Direction: "receive", TotalBytes: t.TotalBytes, FileCount: len(offer.Files), Status: string(transfer.StateActive)}, fileRecords); err != nil {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "could not save transfer state"})
				_ = sess.Send(rej)
				return
			}
			if err := s.transferQueue.Upsert(t); err != nil {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{TransferID: offer.TransferID, ErrorMessage: "could not queue transfer"})
				_ = sess.Send(rej)
				return
			}
			// Register before accepting so Pause and Cancel work from the first byte.
			run := &inboundRun{session: sess}
			s.mu.Lock()
			s.inboundRuns[t.ID] = run
			s.mu.Unlock()
			defer func() {
				s.mu.Lock()
				if s.inboundRuns[t.ID] == run {
					delete(s.inboundRuns, t.ID)
				}
				s.mu.Unlock()
			}()
			rc.LocalStop = func() error {
				s.mu.RLock()
				defer s.mu.RUnlock()
				return run.stop
			}
			rc.BeginFinish = func() error {
				s.mu.Lock()
				defer s.mu.Unlock()
				if run.stop == nil {
					run.finishing = true
				}
				return run.stop
			}

			acc, _ := protocol.NewJSONFrame(protocol.MsgFileAccept, offer.TransferID, protocol.FileAcceptMessage{TransferID: offer.TransferID, ResumeOffsets: resumeOffsets})
			if err := sess.Send(acc); err != nil {
				_ = s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StateInterrupted), t.TransferredBytes)
				return
			}

			s.emitEvent("transfer:started", t)
			progressCh := make(chan transfer.TransferProgress, 32)
			progressDone := make(chan struct{})
			progressErr := make(chan error, 1)
			go func() {
				defer close(progressDone)
				for p := range progressCh {
					s.forwardProgress(p)
					if p.State == transfer.StateCompleted && p.SavedPath != "" {
						if err := s.transferStore.MarkTransferFileCompleted(p.TransferID, p.FileID, p.SavedPath); err != nil {
							select {
							case progressErr <- err:
							default:
							}
						}
					}
				}
			}()

			res, err := rc.ReceiveWithCompleted(s.ctx, connection.IdleTimeoutReader(sess.Conn(), transferIdle), &offer, resumeOffsets, completedPaths, progressCh)
			close(progressCh)
			<-progressDone
			select {
			case persistErr := <-progressErr:
				if err == nil {
					err = fmt.Errorf("persist received file state: %w", persistErr)
				}
			default:
			}

			if err != nil {
				if errors.Is(err, transfer.ErrTransferCancelled) {
					_ = s.transferQueue.UpdateState(t.ID, transfer.StateCancelled, "")
					if storeErr := s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StateCancelled), 0); storeErr != nil {
						s.recordError("persist cancelled transfer: " + storeErr.Error())
					}
					s.emitEvent("transfer:cancelled", t)
					return
				}
				if errors.Is(err, transfer.ErrTransferPaused) {
					_ = s.transferQueue.UpdateState(t.ID, transfer.StatePaused, "")
					if storeErr := s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StatePaused), t.TransferredBytes); storeErr != nil {
						s.recordError("persist paused transfer: " + storeErr.Error())
					}
					s.emitEvent("transfer:paused", t)
					return
				}
				errFrame, _ := protocol.NewJSONFrame(protocol.MsgTransferError, t.ID, protocol.TransferStatusMessage{TransferID: t.ID, Status: string(transfer.StateFailed), ErrorMessage: err.Error()})
				_ = sess.Send(errFrame)
				s.failTransfer(t.ID, err.Error())
				return
			}

			if err := s.transferStore.CompleteTransfer(t.ID); err != nil {
				errFrame, _ := protocol.NewJSONFrame(protocol.MsgTransferError, t.ID, protocol.TransferStatusMessage{TransferID: t.ID, Status: string(transfer.StateFailed), ErrorMessage: "received files, but could not save transfer history"})
				_ = sess.Send(errFrame)
				s.recordError("persist completed transfer: " + err.Error())
				return
			}
			ackFrame, _ := protocol.NewJSONFrame(protocol.MsgTransferComplete, t.ID, protocol.TransferStatusMessage{TransferID: t.ID, Status: string(transfer.StateCompleted)})
			_ = sess.Send(ackFrame)
			_ = s.transferQueue.UpdateState(t.ID, transfer.StateCompleted, "")
			s.emitEvent("transfer:complete", res)
			s.notifyDesktop("Transfer complete", fmt.Sprintf("Received %d file(s) from %s.", res.FilesReceived, t.PeerName))
			return
		}
	}
}

func (s *Service) AcceptTransfer(transferID string) error {
	s.mu.RLock()
	req, ok := s.incomingReqs[transferID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("incoming transfer request %s not found", transferID)
	}
	select {
	case req.decisionCh <- true:
	default: // already answered
	}
	return nil
}

func (s *Service) RejectTransfer(transferID string) error {
	s.mu.RLock()
	req, ok := s.incomingReqs[transferID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("incoming transfer request %s not found", transferID)
	}
	select {
	case req.decisionCh <- false:
	default: // already answered
	}
	return nil
}

func (s *Service) GetIncomingRequests() []*IncomingRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*IncomingRequest, 0, len(s.incomingReqs))
	for _, r := range s.incomingReqs {
		out = append(out, r)
	}
	// Map order is random; keep the queue first-in, first-out so the front card is stable.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ReceivedAt.Equal(out[j].ReceivedAt) {
			return out[i].TransferID < out[j].TransferID
		}
		return out[i].ReceivedAt.Before(out[j].ReceivedAt)
	})
	return out
}

func (s *Service) PauseTransfer(transferID string) error {
	if found, err := s.stopInbound(transferID, transfer.ErrTransferPaused); found {
		return err
	}
	if state, ok := s.transferQueue.State(transferID); !ok {
		return fmt.Errorf("transfer %s not found", transferID)
	} else if state != transfer.StateActive && state != transfer.StateQueued && state != transfer.StatePending {
		return fmt.Errorf("transfer is %s and cannot be paused", state)
	}
	if err := s.transferQueue.Pause(transferID); err != nil {
		return err
	}
	s.mu.Lock()
	s.pausedIDs[transferID] = true
	if runID := s.activeRunIDs[transferID]; runID != 0 {
		s.pausedRunIDs[transferID] = runID
	}
	cancel := s.activeCancels[transferID]
	sess := s.activeSessions[transferID]
	s.mu.Unlock()
	if sess != nil {
		pauseFrame, err := protocol.NewJSONFrame(protocol.MsgTransferPause, transferID, protocol.TransferStatusMessage{TransferID: transferID, Status: string(transfer.StatePaused)})
		if err != nil {
			return err
		}
		if err := sess.Send(pauseFrame); err != nil {
			s.mu.Lock()
			delete(s.pausedIDs, transferID)
			delete(s.pausedRunIDs, transferID)
			s.mu.Unlock()
			_ = s.transferQueue.UpdateState(transferID, transfer.StateActive, "")
			return fmt.Errorf("send pause request: %w", err)
		}
	}
	if err := s.transferStore.UpdateTransferStatus(transferID, string(transfer.StatePaused), 0); err != nil {
		return fmt.Errorf("persist paused transfer: %w", err)
	}
	if cancel != nil {
		cancel()
	}
	return nil
}

func (s *Service) ResumeTransfer(transferID string) error {
	s.mu.Lock()
	job, hasJob := s.outboundJobs[transferID]
	s.mu.Unlock()

	if t, ok := s.transferQueue.Get(transferID); ok && t.Direction == "receive" {
		state, _ := s.transferQueue.State(transferID) // locked read; t is updated concurrently
		return s.requestSenderResume(t.ID, t.PeerID, t.PeerName, string(state))
	} else if !ok {
		// After an app restart the transfer exists only in the database.
		if rec, err := s.transferStore.GetTransfer(transferID); err == nil && rec.Direction == "receive" {
			name := rec.SenderID
			if dev, err := s.deviceStore.GetDevice(rec.SenderID); err == nil && dev.DeviceName != "" {
				name = dev.DeviceName
			}
			return s.requestSenderResume(rec.TransferID, rec.SenderID, name, rec.Status)
		}
	}
	if state, ok := s.transferQueue.State(transferID); !ok {
		return fmt.Errorf("transfer %s not found", transferID)
	} else if state != transfer.StatePaused {
		return fmt.Errorf("transfer is %s, not paused", state)
	}
	if hasJob {
		// Refuse up front rather than send everything and fail at the final checksum.
		if err := job.manifest.VerifySourcesUnchanged(); err != nil {
			return err
		}
	}
	if err := s.transferQueue.Resume(transferID); err != nil {
		return err
	}
	if err := s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateQueued), 0); err != nil {
		return fmt.Errorf("persist resumed transfer: %w", err)
	}
	if hasJob {
		go s.executeOutboundTransfer(job.transfer, job.peer, job.manifest)
	}
	return nil
}

// RetryTransfer re-queues a failed or interrupted outbound transfer from this session.
func (s *Service) RetryTransfer(transferID string) error {
	s.mu.Lock()
	job, hasJob := s.outboundJobs[transferID]
	s.mu.Unlock()
	if !hasJob {
		if s.transferStore == nil {
			return fmt.Errorf("transfer %s cannot be retried: transfer storage is unavailable", transferID)
		}
		rec, err := s.transferStore.GetTransfer(transferID)
		if err != nil {
			return err
		}
		if rec == nil || rec.Direction != "send" || (rec.Status != "failed" && rec.Status != "interrupted" && rec.Status != "paused") {
			return fmt.Errorf("transfer %s is not an eligible outgoing retry", transferID)
		}
		peer, ok := s.discoveryEng.GetRegistry().Get(rec.ReceiverID)
		if !ok || len(peer.Addresses) == 0 {
			return fmt.Errorf("peer %s is not currently available", rec.ReceiverID)
		}
		storedFiles, err := s.transferStore.GetTransferFiles(transferID)
		if err != nil {
			return err
		}
		if len(storedFiles) == 0 {
			return fmt.Errorf("transfer %s has no saved source files", transferID)
		}
		id := s.securityMgr.GetIdentity()
		manifest := &files.Manifest{TransferID: transferID, SenderID: id.DeviceID, SenderName: id.DisplayName, ProtocolVersion: protocol.ProtocolVersion, TotalSize: rec.TotalBytes, SourcePaths: make(map[uint32]string)}
		t := &transfer.Transfer{ID: transferID, PeerID: peer.DeviceID, PeerName: peer.DeviceName, Direction: "send", TotalBytes: rec.TotalBytes, State: transfer.StatePreparing, StartedAt: time.Now()}
		for i, f := range storedFiles {
			info, err := os.Stat(f.SourcePath)
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("retry source %q is unavailable", f.SourcePath)
			}
			if info.Size() != f.FileSize {
				return fmt.Errorf("retry source %q changed size; select it again", f.SourcePath)
			}
			fileID := f.FileID
			if fileID == 0 {
				fileID = uint32(i + 1)
			}
			manifest.SourcePaths[fileID] = f.SourcePath
			manifest.Files = append(manifest.Files, protocol.ManifestEntry{FileID: fileID, RelativePath: f.RelativePath, SizeBytes: f.FileSize, SHA256: f.SHA256, Type: "file"})
			t.Files = append(t.Files, transfer.TransferFile{ID: fileID, Name: f.FileName, RelativePath: f.RelativePath, SourcePath: f.SourcePath, Size: f.FileSize, SHA256: f.SHA256, State: transfer.StatePending})
		}
		if err := s.transferQueue.Add(t); err != nil {
			return err
		}
		job = &outboundJob{transfer: t, peer: *peer, manifest: manifest}
		prepCtx, cancel := context.WithCancel(s.ctx)
		s.mu.Lock()
		s.outboundJobs[transferID] = job
		s.activeCancels[transferID] = cancel
		s.mu.Unlock()
		// Re-hashing the sources can take minutes for big transfers; do it in the
		// background so this call (and a receiver waiting for our answer) returns now.
		go s.verifySourcesAndStart(prepCtx, cancel, t, *peer, manifest, storedFiles)
		return nil
	} else {
		if st, _ := s.transferQueue.State(transferID); st == transfer.StatePreparing {
			return fmt.Errorf("transfer is still being prepared")
		}
		if err := job.manifest.VerifySourcesUnchanged(); err != nil {
			return err
		}
		if _, ok := s.transferQueue.Get(transferID); !ok {
			if err := s.transferQueue.Add(job.transfer); err != nil {
				return err
			}
		}
	}
	if err := s.transferQueue.UpdateState(transferID, transfer.StateQueued, ""); err != nil {
		return err
	}
	if err := s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateQueued), 0); err != nil {
		return err
	}
	go s.executeOutboundTransfer(job.transfer, job.peer, job.manifest)
	return nil
}

func (s *Service) CancelTransfer(transferID string) error {
	if found, err := s.stopInbound(transferID, transfer.ErrTransferCancelled); found {
		return err
	}
	if err := s.transferQueue.Cancel(transferID); err != nil {
		// Not in memory (the app was restarted): cancel a saved, resumable receive here.
		rec, derr := s.transferStore.GetTransfer(transferID)
		if derr != nil || rec == nil || rec.Direction != "receive" || !resumableReceiveStatus(rec.Status) {
			return err
		}
		if uerr := s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateCancelled), 0); uerr != nil {
			return fmt.Errorf("persist cancelled transfer: %w", uerr)
		}
		files.RemoveTransferTemps(filepath.Join(s.dataDir, "tmp"), transferID)
		go s.notifyPeerCancelled(rec.SenderID, transferID)
		return nil
	}
	peerID := ""
	if t, ok := s.transferQueue.Get(transferID); ok {
		peerID = t.PeerID
	}
	s.mu.Lock()
	delete(s.pausedIDs, transferID)
	delete(s.pausedRunIDs, transferID)
	delete(s.outboundJobs, transferID)
	cancel := s.activeCancels[transferID]
	sess := s.activeSessions[transferID]
	s.mu.Unlock()
	delivered := false
	if sess != nil {
		cancelFrame, err := protocol.NewJSONFrame(protocol.MsgTransferCancel, transferID, protocol.TransferStatusMessage{TransferID: transferID, Status: string(transfer.StateCancelled)})
		if err == nil {
			delivered = sess.Send(cancelFrame) == nil
		}
	}
	if !delivered && peerID != "" {
		// Paused or interrupted: no working connection is open (a paused run can still
		// hold its closing one), so tell the other computer separately.
		go s.notifyPeerCancelled(peerID, transferID)
	}
	if err := s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateCancelled), 0); err != nil {
		return fmt.Errorf("persist cancelled transfer: %w", err)
	}
	// A receive that is not running (paused, interrupted) still has partial files.
	files.RemoveTransferTemps(filepath.Join(s.dataDir, "tmp"), transferID)
	if cancel != nil {
		cancel()
	}
	return nil
}

func (s *Service) GetActiveTransfers() []*transfer.Transfer {
	inMem := s.transferQueue.GetAll()
	seen := make(map[string]struct{}, len(inMem))
	for _, t := range inMem {
		seen[t.ID] = struct{}{}
	}

	// Merge persisted history from SQLite so history survives app restarts
	if history, err := s.transferStore.GetTransferHistory(100, 0); err == nil {
		for _, rec := range history {
			if _, ok := seen[rec.TransferID]; ok {
				continue
			}
			peerID := rec.ReceiverID
			if rec.Direction == "receive" {
				peerID = rec.SenderID
			}
			peerName := peerID
			if dev, err := s.deviceStore.GetDevice(peerID); err == nil && dev.DeviceName != "" {
				peerName = dev.DeviceName
			}
			var files []transfer.TransferFile
			if tfiles, err := s.transferStore.GetTransferFiles(rec.TransferID); err == nil {
				for _, tf := range tfiles {
					files = append(files, transfer.TransferFile{
						Name:             tf.FileName,
						RelativePath:     tf.RelativePath,
						Size:             tf.FileSize,
						SHA256:           tf.SHA256,
						TransferredBytes: tf.TransferredBytes,
						State:            transfer.TransferState(tf.Status),
					})
				}
			}
			t := &transfer.Transfer{
				ID:               rec.TransferID,
				PeerID:           peerID,
				PeerName:         peerName,
				Direction:        rec.Direction,
				Files:            files,
				TotalBytes:       rec.TotalBytes,
				TransferredBytes: rec.TransferredBytes,
				State:            transfer.TransferState(rec.Status),
				StartedAt:        rec.CreatedAt,
				ErrorMessage:     rec.ErrorMessage,
			}
			if rec.CompletedAt != nil {
				t.CompletedAt = *rec.CompletedAt
			}
			inMem = append(inMem, t)
		}
	}
	return inMem
}

func (s *Service) GetTransferHistory() ([]storage.TransferRecord, error) {
	return s.transferStore.GetTransferHistory(100, 0)
}

// ClearHistory forgets every finished transfer: its record, file names and
// paths are deleted and the database file is compacted so they are not left
// behind in free pages. Running, paused and interrupted transfers are kept,
// and no file on disk is touched.
func (s *Service) ClearHistory() error {
	ids, err := s.transferStore.ClearHistory()
	s.transferQueue.RemoveFinished(ids)
	if err != nil {
		return err
	}
	return s.afterHistoryDelete(ids)
}

func (s *Service) afterHistoryDelete(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	s.emitEvent("transfer:updated", nil)
	return s.db.Compact()
}

// historyRetentionDays is how long finished transfers are kept; 0 keeps them for good.
func (s *Service) historyRetentionDays() int {
	n, err := strconv.Atoi(s.settingsStore.GetWithDefault("history_retention_days", "0"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// applyHistoryRetention deletes finished transfers older than the chosen period.
func (s *Service) applyHistoryRetention() {
	days := s.historyRetentionDays()
	if days == 0 {
		return
	}
	ids, err := s.transferStore.DeleteFinishedBefore(time.Now().AddDate(0, 0, -days))
	s.transferQueue.RemoveFinished(ids)
	if err != nil {
		s.logger.Warn("history cleanup failed", "error", err)
		return
	}
	if err := s.afterHistoryDelete(ids); err != nil {
		s.logger.Warn("compact database after history cleanup failed", "error", err)
	}
}

func (s *Service) runHistoryRetention(ctx context.Context) {
	s.applyHistoryRetention()
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.applyHistoryRetention()
		}
	}
}

func (s *Service) GeneratePairingCode() (map[string]any, error) {
	code, exp, err := s.securityMgr.GeneratePairingCode(s.settingsStore.GetPairingTimeout())
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"code":       code,
		"expires_at": exp.Format(time.RFC3339),
	}, nil
}

// CancelPairing invalidates any active pairing code and forgets the pairing in progress.
func (s *Service) CancelPairing() {
	s.securityMgr.ClearPairingCode()
	s.endPairing()
}

// DeclinePairing is called when the user dismisses a pairing invite. Further invites from
// that device are answered "declined" for a while, so a sender that keeps regenerating its
// code does not keep reopening the dialog.
func (s *Service) DeclinePairing(peerID string) {
	s.pairMu.Lock()
	if s.pairDeclined == nil {
		s.pairDeclined = map[string]time.Time{}
	}
	s.pairDeclined[peerID] = time.Now().Add(2 * time.Minute)
	s.pairMu.Unlock()
	s.endPairing()
}

// beginOutgoingPairing marks this computer as showing a code for peerID. It fails if it is
// already pairing with someone else.
func (s *Service) beginOutgoingPairing(peerID string, until time.Time) bool {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	if s.pairPeer != "" && time.Now().Before(s.pairUntil) && !(s.pairPeer == peerID && s.pairMode == "show") {
		return false
	}
	s.pairPeer, s.pairMode, s.pairUntil = peerID, "show", until
	return true
}

// beginIncomingPairing decides whether an invite from peerID may open the dialog.
func (s *Service) beginIncomingPairing(peerID string, until time.Time) string {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	now := time.Now()
	if t, ok := s.pairDeclined[peerID]; ok {
		if now.Before(t) {
			return protocol.PairInviteDeclined
		}
		delete(s.pairDeclined, peerID)
	}
	// A newer invite from the device we are already entering a code for just refreshes it.
	if s.pairPeer != "" && now.Before(s.pairUntil) && !(s.pairPeer == peerID && s.pairMode == "enter") {
		return protocol.PairInviteBusy
	}
	s.pairPeer, s.pairMode, s.pairUntil = peerID, "enter", until
	return protocol.PairInviteOK
}

func (s *Service) endPairing() {
	s.pairMu.Lock()
	s.pairPeer, s.pairMode, s.pairUntil = "", "", time.Time{}
	s.pairMu.Unlock()
}

func hasAddress(addrs []net.IP, host string) bool {
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i] // drop the IPv6 zone
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, a := range addrs {
		if a.Equal(ip) {
			return true
		}
	}
	return false
}

// StartPairing generates an 8-digit pairing code and sends a pair invite to the target peer
// so their UI opens in "Enter code" mode. The peer answers the invite; if it is busy,
// declined, or does not know this device, the code is cancelled and the error says why.
func (s *Service) StartPairing(peerID string) (map[string]any, error) {
	peer, ok := s.discoveryEng.GetRegistry().Get(peerID)
	if !ok || len(peer.Addresses) == 0 {
		return nil, fmt.Errorf("peer %s is not available", peerID)
	}
	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		return nil, network.ErrNoEthernetAdapter
	}

	timeout := s.settingsStore.GetPairingTimeout()
	if !s.beginOutgoingPairing(peerID, time.Now().Add(timeout+5*time.Second)) {
		return nil, errors.New("you are already pairing with another device. Finish or cancel that first")
	}
	fail := func(err error) (map[string]any, error) {
		s.securityMgr.ClearPairingCode()
		s.endPairing()
		return nil, err
	}

	code, exp, err := s.securityMgr.GeneratePairingCode(timeout)
	if err != nil {
		return fail(err)
	}
	expiresAt := exp.Format(time.RFC3339)

	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()

	sess, _, err := s.connectToPeer(ctx, peer.Addresses, peer.Port, adapter.IPv6IfIndex)
	if err != nil {
		return fail(fmt.Errorf("could not reach %s: %w", peer.DeviceName, err))
	}
	defer sess.Close()

	tlsCfg, err := s.securityMgr.GetTLSConfig(false)
	if err != nil {
		return fail(err)
	}
	if err := sess.UpgradeToTLS(ctx, tlsCfg, false); err != nil {
		return fail(err)
	}
	if err := s.exchangeHelloClient(sess); err != nil {
		return fail(err)
	}

	id := s.securityMgr.GetIdentity()
	inviteFrame, err := protocol.NewJSONFrame(protocol.MsgPairInvite, "", protocol.PairInviteMessage{
		DeviceID:    id.DeviceID,
		DeviceName:  id.DisplayName,
		Fingerprint: id.Fingerprint,
		ExpiresAt:   expiresAt,
	})
	if err != nil {
		return fail(err)
	}
	if err := sess.Send(inviteFrame); err != nil {
		return fail(fmt.Errorf("could not notify %s: %w", peer.DeviceName, err))
	}

	// Wait briefly for the answer. A version that does not answer invites is treated as
	// "carry on", since it cannot say no.
	_ = sess.Conn().SetReadDeadline(time.Now().Add(3 * time.Second))
	if reply, rerr := sess.Receive(); rerr == nil && reply.MsgType == protocol.MsgPairInvite {
		var r protocol.PairInviteReply
		if json.Unmarshal(reply.Payload, &r) == nil {
			switch r.Status {
			case protocol.PairInviteBusy:
				return fail(fmt.Errorf("%s is pairing with another device right now. Try again in a minute", peer.DeviceName))
			case protocol.PairInviteDeclined:
				return fail(fmt.Errorf("%s declined the pairing request", peer.DeviceName))
			case protocol.PairInviteUnknown:
				return fail(fmt.Errorf("%s does not recognise this device yet. Check that both computers can see each other", peer.DeviceName))
			}
		}
	}

	return map[string]any{
		"code":       code,
		"expires_at": expiresAt,
	}, nil
}

func (s *Service) InitiatePairing(peerID, code string) (*security.PairingResult, error) {
	peer, ok := s.discoveryEng.GetRegistry().Get(peerID)
	if !ok || len(peer.Addresses) == 0 {
		return nil, fmt.Errorf("peer %s is not available", peerID)
	}
	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		return nil, network.ErrNoEthernetAdapter
	}

	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()

	sess, targetIP, err := s.connectToPeer(ctx, peer.Addresses, peer.Port, adapter.IPv6IfIndex)
	if err != nil {
		return nil, err
	}
	defer sess.Close()

	tlsCfg, err := s.securityMgr.GetTLSConfig(false)
	if err != nil {
		return nil, err
	}
	if err := sess.UpgradeToTLS(ctx, tlsCfg, false); err != nil {
		return nil, err
	}

	certFP, fpErr := sess.PeerCertFingerprint()
	if fpErr != nil {
		return nil, fmt.Errorf("peer presented no valid TLS certificate: %w", fpErr)
	}

	binding, err := sess.ChannelBinding()
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = sess.Conn().SetDeadline(deadline)
	}
	res, err := s.securityMgr.InitiatePairing(sess.Conn(), targetIP.String(), peerID, code, binding, certFP)
	if err != nil {
		return nil, err
	}
	_ = s.deviceStore.AddTrustedDevice(res.PeerID, res.PeerName, res.PeerFingerprint)
	s.endPairing()
	return res, nil
}

func (s *Service) GetTrustedDevices() ([]storage.TrustedDevice, error) {
	return s.deviceStore.GetTrustedDevices()
}

func (s *Service) RevokeTrust(deviceID string) error {
	_ = s.securityMgr.RevokeTrust(deviceID)
	return s.deviceStore.RemoveTrustedDevice(deviceID)
}

func (s *Service) GetSettings() (map[string]string, error) {
	all, err := s.settingsStore.GetAll()
	if err != nil {
		return nil, err
	}
	all["device_name"] = s.settingsStore.GetDeviceName()
	all["receive_directory"] = s.settingsStore.GetReceiveDirectory()
	return all, nil
}

// validDeviceName trims and checks the name other computers will see.
func validDeviceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("device name cannot be empty")
	}
	if utf8.RuneCountInString(name) > 64 {
		return "", fmt.Errorf("device name must be at most 64 characters")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("device name contains invalid characters")
		}
	}
	return name, nil
}

func (s *Service) UpdateSetting(key, value string) error {
	if key == "device_name" {
		name, err := validDeviceName(value)
		if err != nil {
			return err
		}
		value = name
	}
	if key == "history_retention_days" {
		switch value {
		case "0", "1", "7", "30", "90":
		default:
			return fmt.Errorf("invalid history retention %q", value)
		}
	}
	if err := s.settingsStore.Set(key, value); err != nil {
		return err
	}
	switch key {
	case "history_retention_days":
		s.applyHistoryRetention()
	case "device_name":
		s.securityMgr.UpdateDisplayName(value)
		s.discoveryEng.SetDeviceName(value)
	case "start_with_windows":
		if err := winplatform.SetRunAtStartup(value == "1"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) GetDiagnostics() DiagnosticInfo {
	id := s.securityMgr.GetIdentity()
	s.mu.RLock()
	errs := append([]string{}, s.recentErrors...)
	s.mu.RUnlock()

	return DiagnosticInfo{
		DeviceID:        id.DeviceID,
		DeviceName:      id.DisplayName,
		Fingerprint:     id.Fingerprint,
		NetworkStatus:   s.networkMgr.GetStatus(),
		DiscoveryStatus: s.discoveryEng.GetStatus(),
		ListenerAddr:    s.connMgr.ListeningAddr(),
		ListenerPort:    s.connMgr.ListeningPort(),
		FirewallRules:   winplatform.CheckFirewallRules(),
		RecentErrors:    errs,
		ProtocolVersion: protocol.ProtocolVersion,
		AppVersion:      "1.1.0",
	}
}

func (s *Service) OpenReceiveFolder() error {
	dir := s.settingsStore.GetReceiveDirectory()
	_ = os.MkdirAll(dir, 0o755)
	if runtime.GOOS == "windows" {
		return exec.Command("explorer", dir).Start()
	}
	return nil
}

type receiverReply struct {
	frame *protocol.Frame
	err   error
}

// readReceiverReply returns the first frame from the receiver that affects the transfer.
func readReceiverReply(sess *connection.Session) receiverReply {
	for {
		frame, err := sess.Receive()
		if err != nil {
			return receiverReply{err: err}
		}
		if frame.MsgType == protocol.MsgPing || frame.MsgType == protocol.MsgPong {
			continue
		}
		return receiverReply{frame: frame}
	}
}

// stoppedByReceiver records a pause or cancel requested by the other computer.
func (s *Service) stoppedByReceiver(transferID string, runID uint64, state transfer.TransferState) {
	s.mu.Lock()
	if s.activeRunIDs[transferID] != runID {
		s.mu.Unlock()
		return
	}
	if state == transfer.StatePaused {
		s.pausedIDs[transferID] = true
		s.pausedRunIDs[transferID] = runID
	} else {
		delete(s.outboundJobs, transferID)
	}
	s.mu.Unlock()
	_ = s.transferQueue.UpdateState(transferID, state, "")
	if err := s.transferStore.UpdateTransferStatus(transferID, string(state), 0); err != nil {
		s.recordError("persist transfer state: " + err.Error())
	}
	s.emitEvent("transfer:"+string(state), map[string]string{"transfer_id": transferID})
}

// stopInbound asks the sender of a streaming incoming transfer to pause or cancel.
// found is false if transferID is not such a transfer. If the transfer is already
// finishing, nothing is stopped and an error says so.
func (s *Service) stopInbound(transferID string, reason error) (found bool, err error) {
	s.mu.Lock()
	run := s.inboundRuns[transferID]
	if run != nil {
		if run.finishing {
			s.mu.Unlock()
			return true, errTransferFinishing
		}
		run.stop = reason
	}
	s.mu.Unlock()
	if run == nil {
		return false, nil
	}

	msgType, state := protocol.MsgTransferPause, transfer.StatePaused
	if errors.Is(reason, transfer.ErrTransferCancelled) {
		msgType, state = protocol.MsgTransferCancel, transfer.StateCancelled
	}
	_ = s.transferQueue.UpdateState(transferID, state, "")
	if err := s.transferStore.UpdateTransferStatus(transferID, string(state), 0); err != nil {
		s.recordError("persist transfer state: " + err.Error())
	}

	// Sent in the background: a stalled sender must not block the UI call.
	go func() {
		frame, err := protocol.NewJSONFrame(msgType, transferID, protocol.TransferStatusMessage{TransferID: transferID, Status: string(state)})
		if err != nil || run.session.Send(frame) != nil {
			_ = run.session.Close()
		}
	}()
	time.AfterFunc(stopGrace, func() { _ = run.session.Close() })
	return true, nil
}

// forwardProgress updates the queue and the UI without letting late progress undo a stop.
func (s *Service) forwardProgress(p transfer.TransferProgress) {
	s.transferQueue.UpdateProgress(p)
	if state, ok := s.transferQueue.State(p.TransferID); ok {
		switch state {
		case transfer.StatePaused, transfer.StateCancelled, transfer.StateFailed:
			return
		}
	}
	s.emitEvent("transfer:progress", p)
}

func (s *Service) failTransfer(id, msg string) {
	_ = s.transferQueue.UpdateState(id, transfer.StateFailed, msg)
	_ = s.transferStore.FailTransfer(id, msg)
	s.emitEvent("transfer:error", map[string]string{
		"transfer_id": id,
		"error":       msg,
	})
	s.notifyDesktop("Transfer failed", "A transfer could not be completed. Open EtherShare to view details.")
}

func (s *Service) recordError(msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), msg)
	s.recentErrors = append(s.recentErrors, entry)
	if len(s.recentErrors) > 25 {
		s.recentErrors = s.recentErrors[len(s.recentErrors)-25:]
	}
}

func (s *Service) notifyDesktop(title, body string) {
	if s.notifications == nil || s.settingsStore == nil || s.settingsStore.GetWithDefault("show_notifications", "1") != "1" {
		return
	}
	if err := s.notifications.SendNotification(notifications.NotificationOptions{
		ID: fmt.Sprintf("ethershare-%d", time.Now().UnixNano()), Title: title, Body: body,
	}); err != nil {
		s.logger.Warn("desktop notification failed", "error", err)
	}
}

func (s *Service) emitEvent(name string, data any) {
	// Events are serialised later on another goroutine; never hand out a live transfer.
	if t, ok := data.(*transfer.Transfer); ok {
		if cur, found := s.transferQueue.Get(t.ID); found {
			data = cur
		} else {
			data = transfer.Snapshot(t)
		}
	}
	if s.eventHook != nil {
		s.eventHook(name, data)
	}
	if s.app != nil {
		s.app.Event.Emit(name, data)
	}
}

func (s *Service) isPaused(transferID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pausedIDs[transferID]
}

func (s *Service) handleOutboundInterruption(transferID string, runID uint64, err error) {
	s.mu.RLock()
	activeRun := s.activeRunIDs[transferID]
	pausedRun := s.pausedRunIDs[transferID]
	s.mu.RUnlock()
	if activeRun != runID {
		return // a newer retry or resume owns this transfer now
	}
	if pausedRun == runID {
		// The pause was recorded when it was requested. Writing it again here could undo a
		// resume that has already happened while this run was still winding down.
		return
	}
	if state, ok := s.transferQueue.State(transferID); ok && state == transfer.StateCancelled {
		return
	}
	msg := "transfer interrupted"
	if err != nil {
		msg = err.Error()
	}
	s.failTransfer(transferID, msg)
}
func (s *Service) exchangeHelloClient(sess *connection.Session) error {
	id := s.securityMgr.GetIdentity()
	helloFrame, err := protocol.NewJSONFrame(protocol.MsgHello, "", protocol.HelloMessage{
		ProtocolVersion: protocol.ProtocolVersion,
		DeviceID:        id.DeviceID,
		DeviceName:      id.DisplayName,
		Fingerprint:     id.Fingerprint,
		Capabilities:    1,
	})
	if err != nil {
		return err
	}
	if err := sess.Send(helloFrame); err != nil {
		return fmt.Errorf("send HELLO: %w", err)
	}
	resp, err := sess.Receive()
	if err != nil {
		return fmt.Errorf("read HELLO response: %w", err)
	}
	if resp.MsgType != protocol.MsgHello {
		return fmt.Errorf("expected HELLO, got 0x%x", resp.MsgType)
	}
	var peerHello protocol.HelloMessage
	if err := json.Unmarshal(resp.Payload, &peerHello); err != nil {
		return fmt.Errorf("decode peer HELLO: %w", err)
	}
	if _, err := protocol.NegotiateVersion(protocol.ProtocolVersion, peerHello.ProtocolVersion); err != nil {
		return err
	}
	return nil
}

func (s *Service) handleHelloServer(sess *connection.Session, frame *protocol.Frame) error {
	var peerHello protocol.HelloMessage
	if err := json.Unmarshal(frame.Payload, &peerHello); err != nil {
		return fmt.Errorf("decode peer HELLO: %w", err)
	}
	if _, err := protocol.NegotiateVersion(protocol.ProtocolVersion, peerHello.ProtocolVersion); err != nil {
		return err
	}
	id := s.securityMgr.GetIdentity()
	reply, err := protocol.NewJSONFrame(protocol.MsgHello, "", protocol.HelloMessage{
		ProtocolVersion: protocol.ProtocolVersion,
		DeviceID:        id.DeviceID,
		DeviceName:      id.DisplayName,
		Fingerprint:     id.Fingerprint,
		Capabilities:    1,
	})
	if err != nil {
		return err
	}
	return sess.Send(reply)
}

func remoteHostWithoutPort(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

func statSelectedPaths(paths []string) []SelectedFileInfo {
	out := make([]SelectedFileInfo, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		out = append(out, SelectedFileInfo{
			Path:  p,
			Name:  filepath.Base(p),
			Size:  info.Size(),
			IsDir: info.IsDir(),
		})
	}
	return out
}

func trustedDeviceIDForFingerprint(peers []security.TrustedPeer, fingerprint string) string {
	for _, peer := range peers {
		if peer.Fingerprint == fingerprint {
			return peer.DeviceID
		}
	}
	return ""
}

// orderedAddresses puts IPv6 link-local addresses first (they are scoped to the
// cable and never stale across networks) and keeps registry order otherwise.
func orderedAddresses(addrs []net.IP) []net.IP {
	out := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		if network.IsIPv6LinkLocal(a) {
			out = append(out, a)
		}
	}
	for _, a := range addrs {
		if !network.IsIPv6LinkLocal(a) {
			out = append(out, a)
		}
	}
	return out
}

// connectToPeer tries each known address in turn so one stale address does not
// make the peer unreachable. It returns the session and the address that worked.
func (s *Service) connectToPeer(ctx context.Context, addrs []net.IP, port int, ifIndex uint32) (*connection.Session, net.IP, error) {
	var lastErr error = fmt.Errorf("peer has no known address")
	cands := orderedAddresses(addrs)
	for i, ip := range cands {
		attempt := ctx
		cancel := func() {}
		if i < len(cands)-1 {
			attempt, cancel = context.WithTimeout(ctx, 4*time.Second)
		}
		sess, err := s.connMgr.Connect(attempt, ip, port, ifIndex)
		cancel()
		if err == nil {
			return sess, ip, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, nil, lastErr
}

const resumeRequestTTL = 2 * time.Minute

// consumeResumeRequest reports whether this side asked the sender to resume
// transferID, so the resulting offer needs no second approval. One use only.
func (s *Service) consumeResumeRequest(transferID, senderID string) bool {
	s.mu.Lock()
	at, ok := s.resumeRequests[transferID]
	delete(s.resumeRequests, transferID)
	s.mu.Unlock()
	if !ok || time.Since(at) > resumeRequestTTL {
		return false
	}
	prev, err := s.transferStore.GetTransfer(transferID)
	return err == nil && prev.Direction == "receive" && prev.SenderID == senderID &&
		resumableReceiveStatus(prev.Status)
}

// resumableReceiveStatus: states in which a received transfer can be restarted
// at the receiver's request (paused by a person, or cut short by a failure).
func resumableReceiveStatus(state string) bool {
	switch transfer.TransferState(state) {
	case transfer.StatePaused, transfer.StateInterrupted, transfer.StateFailed:
		return true
	}
	return false
}

// requestSenderResume asks the sending computer to resume a transfer this side
// paused. The sender re-offers it and consumeResumeRequest lets it through.
// openControlSession connects to a peer for a short one-off message (a resume request or a
// cancel notice) and completes TLS and HELLO. The caller closes the session and cancels ctx.
func (s *Service) openControlSession(ctx context.Context, peerID, peerName string) (*connection.Session, error) {
	peer, ok := s.discoveryEng.GetRegistry().Get(peerID)
	if !ok || len(peer.Addresses) == 0 {
		return nil, fmt.Errorf("%s is not currently available", peerName)
	}
	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		return nil, network.ErrNoEthernetAdapter
	}
	sess, _, err := s.connectToPeer(ctx, peer.Addresses, peer.Port, adapter.IPv6IfIndex)
	if err != nil {
		return nil, err
	}
	tlsCfg, err := s.securityMgr.GetTLSConfigForPeer(peer.DeviceID)
	if err != nil {
		_ = sess.Close()
		return nil, err
	}
	if err := sess.UpgradeToTLS(ctx, tlsCfg, false); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("TLS handshake failed: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = sess.Conn().SetDeadline(deadline)
	}
	if err := s.exchangeHelloClient(sess); err != nil {
		_ = sess.Close()
		return nil, err
	}
	return sess, nil
}

func (s *Service) requestSenderResume(id, peerID, peerName, state string) error {
	if !resumableReceiveStatus(state) {
		return fmt.Errorf("transfer is %s, not paused", state)
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	sess, err := s.openControlSession(ctx, peerID, peerName)
	if err != nil {
		return err
	}
	defer sess.Close()

	s.mu.Lock()
	if s.resumeRequests == nil {
		s.resumeRequests = make(map[string]time.Time)
	}
	s.resumeRequests[id] = time.Now()
	s.mu.Unlock()
	fail := func(err error) error {
		s.mu.Lock()
		delete(s.resumeRequests, id)
		s.mu.Unlock()
		return err
	}

	req, err := protocol.NewJSONFrame(protocol.MsgTransferResume, id, protocol.TransferStatusMessage{TransferID: id})
	if err != nil {
		return fail(err)
	}
	if err := sess.Send(req); err != nil {
		return fail(err)
	}
	resp, err := sess.Receive()
	if err != nil {
		return fail(fmt.Errorf("no answer from %s: %w", peerName, err))
	}
	if resp.MsgType != protocol.MsgTransferResume {
		var msg protocol.TransferStatusMessage
		_ = json.Unmarshal(resp.Payload, &msg)
		if msg.Status == string(transfer.StateCancelled) {
			// The sender cancelled while we were paused: follow it instead of showing an error.
			s.applyPeerCancel(id, peerID)
			return fail(fmt.Errorf("%s cancelled this transfer", peerName))
		}
		reason := msg.ErrorMessage
		if reason == "" {
			reason = "the sender declined to resume"
		}
		return fail(errors.New(reason))
	}
	return nil
}

// handleResumeRequest runs on the sending computer when the receiver asks to
// resume a transfer it paused. Only the authenticated receiver of that
// transfer may ask, and only while the transfer is paused here.
func (s *Service) handleResumeRequest(sess *connection.Session, frame *protocol.Frame) {
	reply := func(msgType uint8, msg string) {
		var f *protocol.Frame
		if msgType == protocol.MsgTransferResume {
			f, _ = protocol.NewJSONFrame(msgType, protocol.ParseTransferID(frame.TransferID), protocol.TransferStatusMessage{Status: "resuming"})
		} else {
			f, _ = protocol.NewJSONFrame(msgType, protocol.ParseTransferID(frame.TransferID), protocol.TransferStatusMessage{ErrorMessage: msg})
		}
		if f != nil {
			_ = sess.Send(f)
		}
	}
	replyCancelled := func() {
		if f, _ := protocol.NewJSONFrame(protocol.MsgFileReject, protocol.ParseTransferID(frame.TransferID), protocol.TransferStatusMessage{
			Status:       string(transfer.StateCancelled),
			ErrorMessage: "the sender cancelled this transfer",
		}); f != nil {
			_ = sess.Send(f)
		}
	}
	certFP, err := sess.PeerCertFingerprint()
	if err != nil || !s.securityMgr.IsTrusted(certFP) {
		reply(protocol.MsgFileReject, "peer is not paired or trusted")
		return
	}
	peers, err := s.securityMgr.GetTrustedPeers()
	if err != nil {
		return
	}
	authID := trustedDeviceIDForFingerprint(peers, certFP)
	var msg protocol.TransferStatusMessage
	if authID == "" || json.Unmarshal(frame.Payload, &msg) != nil || msg.TransferID == "" {
		reply(protocol.MsgFileReject, "invalid resume request")
		return
	}
	var resumeErr error
	if state, ok := s.transferQueue.State(msg.TransferID); ok {
		t, _ := s.transferQueue.Get(msg.TransferID)
		if t.Direction != "send" || t.PeerID != authID {
			reply(protocol.MsgFileReject, "no such transfer to resume")
			return
		}
		switch state {
		case transfer.StatePaused:
			resumeErr = s.ResumeTransfer(msg.TransferID)
		case transfer.StateInterrupted, transfer.StateFailed:
			resumeErr = s.RetryTransfer(msg.TransferID)
		case transfer.StateCancelled:
			replyCancelled()
			return
		default:
			reply(protocol.MsgFileReject, fmt.Sprintf("transfer is %s, not paused", state))
			return
		}
	} else {
		// This computer restarted since the transfer was paused: rebuild it from the database.
		rec, err := s.transferStore.GetTransfer(msg.TransferID)
		if err != nil || rec.Direction != "send" || rec.ReceiverID != authID {
			reply(protocol.MsgFileReject, "no such transfer to resume")
			return
		}
		if rec.Status == string(transfer.StateCancelled) {
			replyCancelled()
			return
		}
		resumeErr = s.RetryTransfer(msg.TransferID)
	}
	if resumeErr != nil {
		reply(protocol.MsgFileReject, resumeErr.Error())
		return
	}
	reply(protocol.MsgTransferResume, "")
}

// notifyPeerCancelled tells the other computer that this side cancelled a transfer that has
// no open connection (it was paused or interrupted). Best effort: if the peer is away it
// finds out the next time it tries to resume.
func (s *Service) notifyPeerCancelled(peerID, transferID string) {
	if s.noCancelNotice {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	sess, err := s.openControlSession(ctx, peerID, peerID)
	if err != nil {
		s.logger.Debug("could not tell peer about cancel", "transfer", transferID, "error", err)
		return
	}
	defer sess.Close()
	f, err := protocol.NewJSONFrame(protocol.MsgTransferCancel, transferID, protocol.TransferStatusMessage{TransferID: transferID, Status: string(transfer.StateCancelled)})
	if err != nil {
		return
	}
	_ = sess.Send(f)
}

// handleCancelNotice runs when the other computer cancels a transfer that was paused or
// interrupted (so no connection was open to carry the news). Only the authenticated peer
// of that transfer may cancel it.
func (s *Service) handleCancelNotice(sess *connection.Session, frame *protocol.Frame) {
	certFP, err := sess.PeerCertFingerprint()
	if err != nil || !s.securityMgr.IsTrusted(certFP) {
		return
	}
	peers, err := s.securityMgr.GetTrustedPeers()
	if err != nil {
		return
	}
	authID := trustedDeviceIDForFingerprint(peers, certFP)
	var msg protocol.TransferStatusMessage
	if authID == "" || json.Unmarshal(frame.Payload, &msg) != nil || msg.TransferID == "" {
		return
	}
	s.applyPeerCancel(msg.TransferID, authID)
}

// applyPeerCancel marks a stopped transfer cancelled because its other side cancelled it.
// Running transfers are left alone: they hear about it on their open connection.
func (s *Service) applyPeerCancel(transferID, peerID string) {
	direction := ""
	if t, ok := s.transferQueue.Get(transferID); ok {
		if t.PeerID != peerID {
			return
		}
		switch state, _ := s.transferQueue.State(transferID); state {
		case transfer.StatePaused, transfer.StateInterrupted, transfer.StateFailed, transfer.StateQueued, transfer.StatePending:
		default:
			return
		}
		direction = t.Direction
		_ = s.transferQueue.UpdateState(transferID, transfer.StateCancelled, "")
	} else {
		rec, err := s.transferStore.GetTransfer(transferID)
		if err != nil || rec == nil {
			return
		}
		other := rec.ReceiverID
		if rec.Direction == "receive" {
			other = rec.SenderID
		}
		switch rec.Status {
		case "paused", "interrupted", "failed", "queued", "pending":
		default:
			return
		}
		if other != peerID {
			return
		}
		direction = rec.Direction
	}
	if err := s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateCancelled), 0); err != nil {
		s.recordError("persist transfer state: " + err.Error())
	}
	s.mu.Lock()
	delete(s.pausedIDs, transferID)
	delete(s.pausedRunIDs, transferID)
	delete(s.outboundJobs, transferID)
	cancel := s.activeCancels[transferID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if direction == "receive" {
		files.RemoveTransferTemps(filepath.Join(s.dataDir, "tmp"), transferID)
	}
	s.emitEvent("transfer:cancelled", map[string]string{"transfer_id": transferID})
}

func preparePercent(done, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(done) / float64(total) * 100
}

// verifySourcesAndStart re-hashes the saved source files of a transfer rebuilt after a
// restart, then queues it. Any changed file fails the transfer with a clear message
// instead of sending data the receiver would reject at the final checksum.
func (s *Service) verifySourcesAndStart(ctx context.Context, cancel context.CancelFunc, t *transfer.Transfer, peer discovery.PeerEndpoint, manifest *files.Manifest, stored []storage.TransferFileRecord) {
	release := func() {
		s.mu.Lock()
		delete(s.activeCancels, t.ID)
		s.mu.Unlock()
		cancel()
	}
	fail := func(msg string) {
		release()
		s.mu.Lock()
		delete(s.outboundJobs, t.ID)
		s.mu.Unlock()
		_ = s.transferQueue.UpdateState(t.ID, transfer.StateFailed, msg)
		_ = s.transferStore.FailTransfer(t.ID, msg)
		s.emitEvent("transfer:error", map[string]string{"transfer_id": t.ID, "error": msg})
	}
	var hashed int64
	var lastEmit time.Time
	for i, f := range stored {
		sum, err := files.ComputeSHA256Ctx(ctx, f.SourcePath, func(n int) {
			hashed += int64(n)
			if time.Since(lastEmit) >= 200*time.Millisecond {
				lastEmit = time.Now()
				s.transferQueue.UpdateProgress(transfer.TransferProgress{TransferID: t.ID, BytesTransferred: hashed, TotalBytes: manifest.TotalSize})
				s.emitEvent("transfer:progress", map[string]any{"transfer_id": t.ID, "state": string(transfer.StatePreparing), "bytes_transferred": hashed, "total_bytes": manifest.TotalSize, "percentage": preparePercent(hashed, manifest.TotalSize)})
			}
		})
		if ctx.Err() != nil {
			release()
			return // cancelled: CancelTransfer already recorded it
		}
		if err != nil || sum != f.SHA256 {
			fail(fmt.Sprintf("source %q changed since it was selected; select it again", f.SourcePath))
			return
		}
		_ = i
	}
	if info := manifest.SourcePaths; info != nil {
		manifest.Stamps = make(map[uint32]files.SourceStamp, len(manifest.Files))
		for _, mf := range manifest.Files {
			if st, err := os.Stat(manifest.SourcePaths[mf.FileID]); err == nil {
				manifest.Stamps[mf.FileID] = files.SourceStamp{Size: st.Size(), ModTime: st.ModTime()}
			}
		}
	}
	t.State = transfer.StateQueued
	if !s.transferQueue.Promote(t) {
		release()
		return
	}
	if err := s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StateQueued), 0); err != nil {
		release()
		_ = s.transferQueue.UpdateState(t.ID, transfer.StateFailed, err.Error())
		return
	}
	release()
	s.emitEvent("transfer:updated", map[string]string{"transfer_id": t.ID})
	s.executeOutboundTransfer(t, peer, manifest)
}

// bytesStillNeeded is the space the receive folder must have for an offer. Bytes
// already received into partial files on the same volume are not needed again, so a
// nearly finished resume is not refused on a nearly full disk.
func (s *Service) bytesStillNeeded(offer *protocol.FileOfferMessage, recvDir string) int64 {
	tmpDir := filepath.Join(s.dataDir, "tmp")
	if !sameVolume(recvDir, tmpDir) {
		return offer.TotalSize
	}
	w, err := files.NewSafeWriter(recvDir, tmpDir, nil)
	if err != nil {
		return offer.TotalSize
	}
	need := offer.TotalSize
	for _, f := range offer.Files {
		need -= w.PartialOffset(offer.TransferID, f.FileID, f.RelativePath, f.SizeBytes)
	}
	if need < 0 {
		need = 0
	}
	return need
}

// sameVolume reports whether two paths are on the same drive (Windows) or, where drives
// do not exist, assumes they are.
func sameVolume(a, b string) bool {
	va, errA := filepath.Abs(a)
	vb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(filepath.VolumeName(va), filepath.VolumeName(vb))
}

// throttled wraps a session so tests can make transfers take a predictable time.
func (s *Service) throttled(sess *connection.Session) interface{ Send(*protocol.Frame) error } {
	if s.sendDelay <= 0 {
		return sess
	}
	return &slowSession{Session: sess, delay: s.sendDelay}
}

type slowSession struct {
	*connection.Session
	delay time.Duration
	sent  int
}

func (w *slowSession) Send(f *protocol.Frame) error {
	err := w.Session.Send(f)
	w.sent += len(f.Payload)
	if w.sent >= 4<<20 {
		w.sent = 0
		time.Sleep(w.delay)
	}
	return err
}
