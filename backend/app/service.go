package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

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

// Service is the Wails-bound Application Service Layer.
type Service struct {
	app     *application.App
	logger  *slog.Logger
	dataDir string
	ctx     context.Context
	cancel  context.CancelFunc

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

	mu            sync.RWMutex
	incomingReqs  map[string]*IncomingRequest
	activeCancels map[string]context.CancelFunc
	pausedIDs     map[string]bool
	outboundJobs  map[string]*outboundJob
	recentErrors  []string
}

type outboundJob struct {
	transfer *transfer.Transfer
	peer     discovery.PeerEndpoint
	manifest *files.Manifest
}

// NewService creates the EtherShare Application Service.
func NewService(logger *slog.Logger) (*Service, error) {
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

	// Clean up any orphaned temporary files from previous crashed runs
	_ = files.CleanupOrphans(filepath.Join(dataDir, "tmp"))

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
		logger:        logger.With("component", "app.service"),
		dataDir:       dataDir,
		db:            db,
		deviceStore:   deviceStore,
		transferStore: transferStore,
		settingsStore: settingsStore,
		networkMgr:    netMgr,
		discoveryEng:  discEng,
		connMgr:       connMgr,
		securityMgr:   secMgr,
		transferQueue: queue,
		sendSem:       make(chan struct{}, maxConcurrent),
		incomingReqs:  make(map[string]*IncomingRequest),
		activeCancels: make(map[string]context.CancelFunc),
		pausedIDs:     make(map[string]bool),
		outboundJobs:  make(map[string]*outboundJob),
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
	manifest, err := files.BuildManifest(id.DeviceID, id.DisplayName, paths)
	if err != nil {
		return "", err
	}

	t := &transfer.Transfer{
		ID:         manifest.TransferID,
		PeerID:     peer.DeviceID,
		PeerName:   peer.DeviceName,
		Direction:  "send",
		TotalBytes: manifest.TotalSize,
		State:      transfer.StateQueued,
		StartedAt:  time.Now(),
	}
	for _, mf := range manifest.Files {
		srcPath := manifest.SourcePaths[mf.FileID]
		t.Files = append(t.Files, transfer.TransferFile{
			ID:           mf.FileID,
			Name:         filepath.Base(mf.RelativePath),
			RelativePath: mf.RelativePath,
			SourcePath:   srcPath,
			Size:         mf.SizeBytes,
			SHA256:       mf.SHA256,
			State:        transfer.StatePending,
		})
	}

	_ = s.transferQueue.Add(t)
	_ = s.transferStore.CreateTransfer(storage.TransferRecord{
		TransferID: t.ID,
		SenderID:   id.DeviceID,
		ReceiverID: peer.DeviceID,
		Direction:  "send",
		TotalBytes: t.TotalBytes,
		FileCount:  len(t.Files),
		Status:     string(transfer.StateQueued),
	})
	for _, tf := range t.Files {
		_ = s.transferStore.AddTransferFile(storage.TransferFileRecord{
			TransferID:   t.ID,
			FileName:     tf.Name,
			RelativePath: tf.RelativePath,
			FileSize:     tf.Size,
			SHA256:       tf.SHA256,
			Status:       string(transfer.StatePending),
		})
	}

	job := &outboundJob{transfer: t, peer: *peer, manifest: manifest}
	s.mu.Lock()
	s.outboundJobs[t.ID] = job
	s.mu.Unlock()

	go s.executeOutboundTransfer(t, *peer, manifest)
	return t.ID, nil
}

func (s *Service) executeOutboundTransfer(t *transfer.Transfer, peer discovery.PeerEndpoint, manifest *files.Manifest) {
	txCtx, cancel := context.WithCancel(s.ctx)
	s.mu.Lock()
	s.activeCancels[t.ID] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.activeCancels, t.ID)
		s.mu.Unlock()
		cancel()
	}()

	// Enforce configured max concurrent transfers
	select {
	case s.sendSem <- struct{}{}:
		defer func() { <-s.sendSem }()
	case <-txCtx.Done():
		s.handleOutboundInterruption(t.ID, txCtx.Err())
		return
	}

	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		s.failTransfer(t.ID, network.ErrNoEthernetAdapter.Error())
		return
	}

	// Prefer IPv6 link-local, fallback to IPv4
	targetIP := peer.Addresses[0]
	for _, a := range peer.Addresses {
		if network.IsIPv6LinkLocal(a) {
			targetIP = a
			break
		}
	}

	sess, err := s.connMgr.Connect(txCtx, targetIP, peer.Port, adapter.IPv6IfIndex)
	if err != nil {
		s.handleOutboundInterruption(t.ID, err)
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
		s.handleOutboundInterruption(t.ID, fmt.Errorf("TLS handshake failed: %w", err))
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
		s.handleOutboundInterruption(t.ID, err)
		return
	}

	resp, err := sess.Receive()
	if err != nil {
		s.handleOutboundInterruption(t.ID, err)
		return
	}
	if resp.MsgType == protocol.MsgFileReject {
		var rejMsg protocol.TransferStatusMessage
		_ = json.Unmarshal(resp.Payload, &rejMsg)
		reason := "Transfer declined by receiver"
		if rejMsg.ErrorMessage != "" {
			reason = rejMsg.ErrorMessage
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

	_ = s.transferQueue.UpdateState(t.ID, transfer.StateActive, "")
	_ = s.transferStore.UpdateTransferStatus(t.ID, string(transfer.StateActive), 0)

	progressCh := make(chan transfer.TransferProgress, 32)
	go func() {
		for p := range progressCh {
			s.transferQueue.UpdateProgress(p)
			s.emitEvent("transfer:progress", p)
		}
	}()

	sender := transfer.NewSender(s.settingsStore.GetChunkSize(), s.logger)
	err = sender.Send(txCtx, sess.Conn(), t, acceptMsg.ResumeOffsets, progressCh)
	close(progressCh)

	if err != nil {
		if s.isPaused(t.ID) {
			pauseFrame, _ := protocol.NewJSONFrame(protocol.MsgTransferPause, t.ID, protocol.TransferStatusMessage{
				TransferID: t.ID,
				Status:     string(transfer.StatePaused),
			})
			_ = sess.Send(pauseFrame)
		}
		s.handleOutboundInterruption(t.ID, err)
		return
	}

	// Wait for receiver's verification ACK (MsgTransferComplete or MsgTransferError)
	ack, err := sess.Receive()
	if err != nil {
		s.handleOutboundInterruption(t.ID, fmt.Errorf("missing receiver verification ack: %w", err))
		return
	}
	if ack.MsgType == protocol.MsgTransferError {
		var errMsg protocol.TransferStatusMessage
		_ = json.Unmarshal(ack.Payload, &errMsg)
		msg := errMsg.ErrorMessage
		if msg == "" {
			msg = "receiver verification failed"
		}
		s.failTransfer(t.ID, msg)
		return
	}
	if ack.MsgType != protocol.MsgTransferComplete {
		s.failTransfer(t.ID, "unexpected completion response from receiver")
		return
	}

	s.mu.Lock()
	delete(s.outboundJobs, t.ID)
	delete(s.pausedIDs, t.ID)
	s.mu.Unlock()

	_ = s.transferQueue.UpdateState(t.ID, transfer.StateCompleted, "")
	_ = s.transferStore.CompleteTransfer(t.ID)
	s.emitEvent("transfer:complete", t)
}

func (s *Service) handleInboundSession(sess *connection.Session) {
	defer sess.Close()
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Minute)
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

		case protocol.MsgPairRequest:
			remoteHost := remoteHostWithoutPort(sess.Conn().RemoteAddr().String())
			certFP, fpErr := sess.PeerCertFingerprint()
			if fpErr != nil {
				s.logger.Warn("pairing rejected: missing TLS peer certificate", "remote", remoteHost, "error", fpErr)
				return
			}
			res, err := s.securityMgr.AcceptPairing(sess.Conn(), remoteHost, frame)
			if err != nil {
				s.logger.Warn("pairing failed", "remote", remoteHost, "error", err)
				return
			}
			if res.PeerFingerprint != certFP {
				s.logger.Warn("pairing rejected: fingerprint mismatch with TLS certificate", "remote", remoteHost)
				_ = s.securityMgr.RevokeTrust(res.PeerID)
				return
			}
			_ = s.deviceStore.AddTrustedDevice(res.PeerID, res.PeerName, res.PeerFingerprint, "")
			s.emitEvent("peer:paired", res)
			return

		case protocol.MsgFileOffer:
			certFP, fpErr := sess.PeerCertFingerprint()
			if fpErr != nil || !s.securityMgr.IsTrusted(certFP) {
				s.logger.Warn("rejected file offer from untrusted peer", "error", fpErr)
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, "", protocol.TransferStatusMessage{
					ErrorMessage: "peer is not paired or trusted",
				})
				_ = sess.Send(rej)
				return
			}
			var offer protocol.FileOfferMessage
			if err := json.Unmarshal(frame.Payload, &offer); err != nil {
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

			// Enforce free disk space before accepting offer
			recvDir := s.settingsStore.GetReceiveDirectory()
			if freeBytes, diskErr := winplatform.GetFreeDiskSpace(recvDir); diskErr == nil {
				if uint64(offer.TotalSize) > freeBytes {
					rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
						TransferID:   offer.TransferID,
						ErrorMessage: fmt.Sprintf("insufficient disk space (need %d bytes, %d available)", offer.TotalSize, freeBytes),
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
			if autoAccept {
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

				select {
				case accepted = <-req.decisionCh:
				case <-ctx.Done():
					accepted = false
				}

				s.mu.Lock()
				delete(s.incomingReqs, offer.TransferID)
				s.mu.Unlock()
			}

			if !accepted {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
					TransferID: offer.TransferID,
					Status:     "rejected",
				})
				_ = sess.Send(rej)
				return
			}

			rc := transfer.NewReceiver(
				recvDir,
				filepath.Join(s.dataDir, "tmp"),
				s.settingsStore.GetOverwritePolicy(),
				s.logger,
			)
			resumeOffsets := rc.ComputeResumeOffsets(&offer)

			acc, _ := protocol.NewJSONFrame(protocol.MsgFileAccept, offer.TransferID, protocol.FileAcceptMessage{
				TransferID:    offer.TransferID,
				ResumeOffsets: resumeOffsets,
			})
			if err := sess.Send(acc); err != nil {
				return
			}

			id := s.securityMgr.GetIdentity()
			t := &transfer.Transfer{
				ID:         offer.TransferID,
				PeerID:     offer.SenderID,
				PeerName:   offer.SenderName,
				Direction:  "receive",
				TotalBytes: offer.TotalSize,
				State:      transfer.StateActive,
				StartedAt:  time.Now(),
			}
			for _, mf := range offer.Files {
				t.Files = append(t.Files, transfer.TransferFile{
					ID:           mf.FileID,
					Name:         filepath.Base(mf.RelativePath),
					RelativePath: mf.RelativePath,
					Size:         mf.SizeBytes,
					SHA256:       mf.SHA256,
					State:        transfer.StatePending,
				})
			}
			_ = s.transferQueue.Add(t)
			_ = s.transferStore.CreateTransfer(storage.TransferRecord{
				TransferID: t.ID,
				SenderID:   offer.SenderID,
				ReceiverID: id.DeviceID,
				Direction:  "receive",
				TotalBytes: t.TotalBytes,
				FileCount:  len(offer.Files),
				Status:     string(transfer.StateActive),
			})
			for _, tf := range t.Files {
				_ = s.transferStore.AddTransferFile(storage.TransferFileRecord{
					TransferID:   t.ID,
					FileName:     tf.Name,
					RelativePath: tf.RelativePath,
					FileSize:     tf.Size,
					SHA256:       tf.SHA256,
					Status:       string(transfer.StatePending),
				})
			}

			s.emitEvent("transfer:started", t)
			progressCh := make(chan transfer.TransferProgress, 32)
			go func() {
				for p := range progressCh {
					s.transferQueue.UpdateProgress(p)
					s.emitEvent("transfer:progress", p)
				}
			}()

			res, err := rc.Receive(ctx, sess.Conn(), &offer, resumeOffsets, progressCh)
			close(progressCh)

			if err != nil {
				errFrame, _ := protocol.NewJSONFrame(protocol.MsgTransferError, t.ID, protocol.TransferStatusMessage{
					TransferID:   t.ID,
					Status:       string(transfer.StateFailed),
					ErrorMessage: err.Error(),
				})
				_ = sess.Send(errFrame)
				s.failTransfer(t.ID, err.Error())
				return
			}

			ackFrame, _ := protocol.NewJSONFrame(protocol.MsgTransferComplete, t.ID, protocol.TransferStatusMessage{
				TransferID: t.ID,
				Status:     string(transfer.StateCompleted),
			})
			_ = sess.Send(ackFrame)
			_ = s.transferQueue.UpdateState(t.ID, transfer.StateCompleted, "")
			_ = s.transferStore.CompleteTransfer(t.ID)
			s.emitEvent("transfer:complete", res)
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
	req.decisionCh <- true
	return nil
}

func (s *Service) RejectTransfer(transferID string) error {
	s.mu.RLock()
	req, ok := s.incomingReqs[transferID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("incoming transfer request %s not found", transferID)
	}
	req.decisionCh <- false
	return nil
}

func (s *Service) GetIncomingRequests() []*IncomingRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*IncomingRequest, 0, len(s.incomingReqs))
	for _, r := range s.incomingReqs {
		out = append(out, r)
	}
	return out
}

func (s *Service) PauseTransfer(transferID string) error {
	s.mu.Lock()
	s.pausedIDs[transferID] = true
	cancel, ok := s.activeCancels[transferID]
	s.mu.Unlock()

	if err := s.transferQueue.Pause(transferID); err != nil {
		return err
	}
	_ = s.transferStore.UpdateTransferStatus(transferID, string(transfer.StatePaused), 0)
	if ok {
		cancel()
	}
	return nil
}

func (s *Service) ResumeTransfer(transferID string) error {
	s.mu.Lock()
	delete(s.pausedIDs, transferID)
	job, hasJob := s.outboundJobs[transferID]
	s.mu.Unlock()

	if err := s.transferQueue.Resume(transferID); err != nil {
		return err
	}
	_ = s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateQueued), 0)
	if hasJob {
		go s.executeOutboundTransfer(job.transfer, job.peer, job.manifest)
	}
	return nil
}

// RetryTransfer re-queues a failed or interrupted outbound transfer from this session.
func (s *Service) RetryTransfer(transferID string) error {
	s.mu.Lock()
	delete(s.pausedIDs, transferID)
	job, hasJob := s.outboundJobs[transferID]
	s.mu.Unlock()
	if !hasJob {
		return fmt.Errorf("transfer %s cannot be retried (source job unavailable)", transferID)
	}
	if err := s.transferQueue.UpdateState(transferID, transfer.StateQueued, ""); err != nil {
		return err
	}
	_ = s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateQueued), 0)
	go s.executeOutboundTransfer(job.transfer, job.peer, job.manifest)
	return nil
}

func (s *Service) CancelTransfer(transferID string) error {
	s.mu.Lock()
	delete(s.pausedIDs, transferID)
	delete(s.outboundJobs, transferID)
	cancel, ok := s.activeCancels[transferID]
	s.mu.Unlock()

	if err := s.transferQueue.Cancel(transferID); err != nil {
		return err
	}
	_ = s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateCancelled), 0)
	if ok {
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

func (s *Service) InitiatePairing(peerID, code string) (*security.PairingResult, error) {
	peer, ok := s.discoveryEng.GetRegistry().Get(peerID)
	if !ok || len(peer.Addresses) == 0 {
		return nil, fmt.Errorf("peer %s is not available", peerID)
	}
	adapter := s.networkMgr.GetSelectedAdapter()
	if adapter == nil {
		return nil, network.ErrNoEthernetAdapter
	}

	targetIP := peer.Addresses[0]
	for _, a := range peer.Addresses {
		if network.IsIPv6LinkLocal(a) {
			targetIP = a
			break
		}
	}

	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()

	sess, err := s.connMgr.Connect(ctx, targetIP, peer.Port, adapter.IPv6IfIndex)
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

	res, err := s.securityMgr.InitiatePairing(sess.Conn(), targetIP.String(), peerID, code)
	if err != nil {
		return nil, err
	}
	if res.PeerFingerprint != certFP {
		_ = s.securityMgr.RevokeTrust(res.PeerID)
		return nil, fmt.Errorf("peer identity mismatch with TLS certificate")
	}
	_ = s.deviceStore.AddTrustedDevice(res.PeerID, res.PeerName, res.PeerFingerprint, "")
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

func (s *Service) UpdateSetting(key, value string) error {
	if err := s.settingsStore.Set(key, value); err != nil {
		return err
	}
	switch key {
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
		AppVersion:      "0.7.0-dev",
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

func (s *Service) failTransfer(id, msg string) {
	_ = s.transferQueue.UpdateState(id, transfer.StateFailed, msg)
	_ = s.transferStore.FailTransfer(id, msg)
	s.emitEvent("transfer:error", map[string]string{
		"transfer_id": id,
		"error":       msg,
	})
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

func (s *Service) emitEvent(name string, data any) {
	if s.app != nil {
		s.app.Event.Emit(name, data)
	}
}

func (s *Service) isPaused(transferID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pausedIDs[transferID]
}

func (s *Service) handleOutboundInterruption(transferID string, err error) {
	if s.isPaused(transferID) {
		_ = s.transferQueue.UpdateState(transferID, transfer.StatePaused, "")
		_ = s.transferStore.UpdateTransferStatus(transferID, string(transfer.StatePaused), 0)
		return
	}
	if t, ok := s.transferQueue.Get(transferID); ok && t.State == transfer.StateCancelled {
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
