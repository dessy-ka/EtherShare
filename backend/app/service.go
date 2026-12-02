package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
	TransferID string                   `json:"transfer_id"`
	SenderID   string                   `json:"sender_id"`
	SenderName string                   `json:"sender_name"`
	Trusted    bool                     `json:"trusted"`
	FileCount  int                      `json:"file_count"`
	TotalSize  int64                    `json:"total_size"`
	FileNames  []string                 `json:"file_names"`
	ReceivedAt time.Time                `json:"received_at"`
	offer      *protocol.FileOfferMessage
	session    *connection.Session
	decisionCh chan bool
}

// DiagnosticInfo aggregates network, discovery, listener, and firewall diagnostics (Section 11.1).
type DiagnosticInfo struct {
	DeviceID         string                           `json:"device_id"`
	DeviceName       string                           `json:"device_name"`
	Fingerprint      string                           `json:"fingerprint"`
	NetworkStatus    network.NetworkStatus            `json:"network_status"`
	DiscoveryStatus  discovery.DiscoveryStatus        `json:"discovery_status"`
	ListenerAddr     string                           `json:"listener_addr"`
	ListenerPort     int                              `json:"listener_port"`
	FirewallRules    []winplatform.FirewallRuleStatus `json:"firewall_rules"`
	RecentErrors     []string                         `json:"recent_errors"`
	ProtocolVersion  uint16                           `json:"protocol_version"`
	AppVersion       string                           `json:"app_version"`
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
	app      *application.App
	logger   *slog.Logger
	dataDir  string
	ctx      context.Context
	cancel   context.CancelFunc

	db            *storage.Database
	deviceStore   *storage.DeviceStore
	transferStore *storage.TransferStore
	settingsStore *storage.SettingsStore

	networkMgr    *network.Manager
	discoveryEng  *discovery.Engine
	connMgr       *connection.Manager
	securityMgr   *security.Manager
	transferQueue *transfer.Queue

	mu              sync.RWMutex
	incomingReqs    map[string]*IncomingRequest
	activeCancels   map[string]context.CancelFunc
	recentErrors    []string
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
	queue := transfer.NewQueue(settingsStore.GetMaxConcurrentTransfers(), logger)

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
		incomingReqs:  make(map[string]*IncomingRequest),
		activeCancels: make(map[string]context.CancelFunc),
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
	for i, mf := range manifest.Files {
		srcPath := paths[0]
		if i < len(paths) {
			srcPath = paths[i]
		}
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

	go s.executeOutboundTransfer(t, *peer, *adapter, manifest)
	return t.ID, nil
}

func (s *Service) executeOutboundTransfer(t *transfer.Transfer, peer discovery.PeerEndpoint, adapter network.EthernetAdapter, manifest *files.Manifest) {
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
		s.failTransfer(t.ID, err.Error())
		return
	}
	defer sess.Close()

	tlsCfg, err := s.securityMgr.GetTLSConfig(false)
	if err != nil {
		s.failTransfer(t.ID, err.Error())
		return
	}
	if err := sess.UpgradeToTLS(txCtx, tlsCfg, false); err != nil {
		s.failTransfer(t.ID, "TLS handshake failed: "+err.Error())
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
		s.failTransfer(t.ID, err.Error())
		return
	}

	resp, err := sess.Receive()
	if err != nil {
		s.failTransfer(t.ID, err.Error())
		return
	}
	if resp.MsgType == protocol.MsgFileReject {
		s.failTransfer(t.ID, "Transfer declined by receiver")
		return
	}
	if resp.MsgType != protocol.MsgFileAccept {
		s.failTransfer(t.ID, "Unexpected response from peer")
		return
	}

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
	err = sender.Send(txCtx, sess.Conn(), t, nil, progressCh)
	close(progressCh)

	if err != nil {
		s.failTransfer(t.ID, err.Error())
		return
	}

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
		case protocol.MsgPairRequest:
			remote := sess.Conn().RemoteAddr().String()
			res, err := s.securityMgr.AcceptPairing(sess.Conn(), remote, frame)
			if err != nil {
				s.logger.Warn("pairing failed", "remote", remote, "error", err)
				return
			}
			_ = s.deviceStore.AddTrustedDevice(res.PeerID, res.PeerName, res.PeerFingerprint, "")
			s.emitEvent("peer:paired", res)
			return

		case protocol.MsgFileOffer:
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

			var names []string
			for i, f := range offer.Files {
				if i >= 5 {
					break
				}
				names = append(names, filepath.Base(f.RelativePath))
			}

			req := &IncomingRequest{
				TransferID: offer.TransferID,
				SenderID:   offer.SenderID,
				SenderName: offer.SenderName,
				Trusted:    s.deviceStore.IsTrusted(offer.SenderID),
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

			var accepted bool
			select {
			case accepted = <-req.decisionCh:
			case <-ctx.Done():
				accepted = false
			}

			s.mu.Lock()
			delete(s.incomingReqs, offer.TransferID)
			s.mu.Unlock()

			if !accepted {
				rej, _ := protocol.NewJSONFrame(protocol.MsgFileReject, offer.TransferID, protocol.TransferStatusMessage{
					TransferID: offer.TransferID,
					Status:     "rejected",
				})
				_ = sess.Send(rej)
				return
			}

			acc, _ := protocol.NewJSONFrame(protocol.MsgFileAccept, offer.TransferID, protocol.FileAcceptMessage{
				TransferID: offer.TransferID,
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

			progressCh := make(chan transfer.TransferProgress, 32)
			go func() {
				for p := range progressCh {
					s.transferQueue.UpdateProgress(p)
					s.emitEvent("transfer:progress", p)
				}
			}()

			rc := transfer.NewReceiver(
				s.settingsStore.GetReceiveDirectory(),
				filepath.Join(s.dataDir, "tmp"),
				s.settingsStore.GetOverwritePolicy(),
				s.logger,
			)
			res, err := rc.Receive(ctx, sess.Conn(), &offer, progressCh)
			close(progressCh)

			if err != nil {
				s.failTransfer(t.ID, err.Error())
				return
			}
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
	return s.transferQueue.Pause(transferID)
}

func (s *Service) ResumeTransfer(transferID string) error {
	return s.transferQueue.Resume(transferID)
}

func (s *Service) CancelTransfer(transferID string) error {
	s.mu.RLock()
	cancel, ok := s.activeCancels[transferID]
	s.mu.RUnlock()
	if ok {
		cancel()
	}
	_ = s.transferStore.UpdateTransferStatus(transferID, string(transfer.StateCancelled), 0)
	return s.transferQueue.Cancel(transferID)
}

func (s *Service) GetActiveTransfers() []*transfer.Transfer {
	return s.transferQueue.GetAll()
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

	res, err := s.securityMgr.InitiatePairing(sess.Conn(), targetIP.String(), peerID, code)
	if err != nil {
		return nil, err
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
	if key == "device_name" {
		s.securityMgr.UpdateDisplayName(value)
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
