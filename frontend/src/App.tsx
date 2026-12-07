import React, { useCallback, useEffect, useState } from 'react';
import { Sidebar, type NavSection } from './components/Sidebar';
import { PairingDialog } from './components/PairingDialog';
import { CompletionModal } from './components/CompletionModal';
import { Send } from './pages/Send';
import { AllTransfers } from './pages/AllTransfers';
import { Receive } from './pages/Receive';
import { ReceivedFiles } from './pages/ReceivedFiles';
import { Settings, type AccentColor, type Appearance } from './pages/Settings';
import { bridge } from './services/wailsBridge';
import type {
  IncomingRequest,
  NetworkStatus,
  PeerEndpoint,
  SelectedFileInfo,
  Transfer,
  TransferProgress,
  TrustedDevice,
} from './types/ethershare';

type ActivePage = 'send' | 'transfers' | 'receive' | 'received' | 'settings';

export const App: React.FC = () => {
  const [page, setPage] = useState<ActivePage>('send');
  const [networkStatus, setNetworkStatus] = useState<NetworkStatus | null>(null);
  const [peers, setPeers] = useState<PeerEndpoint[]>([]);
  const [selectedPeerID, setSelectedPeerID] = useState('');
  const [selectedFiles, setSelectedFiles] = useState<SelectedFileInfo[]>([]);
  const [sending, setSending] = useState(false);

  const [transfers, setTransfers] = useState<Transfer[]>([]);
  const [incomingReqs, setIncomingReqs] = useState<IncomingRequest[]>([]);
  const [trustedDevices, setTrustedDevices] = useState<TrustedDevice[]>([]);
  const [settings, setSettings] = useState<Record<string, string>>({});

  const [pairingPeer, setPairingPeer] = useState<PeerEndpoint | null>(null);
  const [completionMsg, setCompletionMsg] = useState('');
  const [showCompletion, setShowCompletion] = useState(false);
  const [toastMsg, setToastMsg] = useState('');
  const [appearance, setAppearance] = useState<Appearance>('system');
  const [accentColor, setAccentColor] = useState<AccentColor>('blue');

  const showToast = useCallback((msg: string) => {
    setToastMsg(msg);
    window.setTimeout(() => {
      setToastMsg((cur) => (cur === msg ? '' : cur));
    }, 2600);
  }, []);

  // Apply the saved appearance and accent palette, following OS changes in system mode.
  useEffect(() => {
    const root = document.documentElement;
    const systemPreference = window.matchMedia('(prefers-color-scheme: dark)');
    const applyTheme = () => {
      const resolvedTheme = appearance === 'system'
        ? (systemPreference.matches ? 'dark' : 'light')
        : appearance;
      root.setAttribute('data-theme', resolvedTheme);
      root.setAttribute('data-accent', accentColor);
    };

    applyTheme();
    if (appearance !== 'system') return;
    systemPreference.addEventListener('change', applyTheme);
    return () => systemPreference.removeEventListener('change', applyTheme);
  }, [appearance, accentColor]);

  const refreshAll = useCallback(async () => {
    try {
      const [ns, p, tr, reqs, td, cfg] = await Promise.all([
        bridge.getNetworkStatus(),
        bridge.getPeers(),
        bridge.getActiveTransfers(),
        bridge.getIncomingRequests(),
        bridge.getTrustedDevices(),
        bridge.getSettings(),
      ]);
      setNetworkStatus(ns);
      setPeers(p || []);
      if (!selectedPeerID && p && p.length > 0) {
        setSelectedPeerID(p[0].device_id);
      }
      setTransfers(tr || []);
      setIncomingReqs(reqs || []);
      setTrustedDevices(td || []);
      const savedAppearance = cfg?.appearance;
      if (savedAppearance === 'system' || savedAppearance === 'light' || savedAppearance === 'dark') {
        setAppearance(savedAppearance);
      }
      const savedAccentColor = cfg?.accent_color;
      if (savedAccentColor === 'blue' || savedAccentColor === 'violet' || savedAccentColor === 'teal' || savedAccentColor === 'amber') {
        setAccentColor(savedAccentColor as AccentColor);
      }
      setSettings(cfg || {});
    } catch {
      // ignore when running outside Wails
    }
  }, [selectedPeerID]);

  useEffect(() => {
    refreshAll();

    const unsubs = [
      bridge.on('network:status_changed', (ns) => setNetworkStatus(ns as NetworkStatus)),
      bridge.on('peer:added', () => bridge.getPeers().then((p) => setPeers(p || []))),
      bridge.on('peer:updated', () => bridge.getPeers().then((p) => setPeers(p || []))),
      bridge.on('peer:removed', () => bridge.getPeers().then((p) => setPeers(p || []))),
      bridge.on('transfer:requested', () =>
        bridge.getIncomingRequests().then((r) => setIncomingReqs(r || []))
      ),
      bridge.on('transfer:started', () =>
        bridge.getActiveTransfers().then((list) => setTransfers(list || []))
      ),
      bridge.on('transfer:progress', (raw) => {
        const p = raw as TransferProgress;
        setTransfers((prev) =>
          prev.map((t) =>
            t.id === p.transfer_id
              ? {
                  ...t,
                  transferred_bytes: p.bytes_transferred,
                  speed_bps: p.speed_bps,
                  eta_seconds: p.eta_seconds,
                  percentage: p.percentage,
                  state: p.state,
                }
              : t
          )
        );
      }),
      bridge.on('transfer:complete', (raw) => {
        const completion = raw as { direction?: string; files_received?: number };
        bridge.getActiveTransfers().then((list) => {
          const all = list || [];
          setTransfers(all);

          if (completion.direction === 'send') {
            const stillSending = all.some(
              (t) => t.direction === 'send' && (t.state === 'active' || t.state === 'queued')
            );
            if (!stillSending) {
              setCompletionMsg('Your files have been sent successfully. You can safely close EtherShare.');
              setShowCompletion(true);
            }
          } else if (typeof completion.files_received === 'number') {
            const noun = completion.files_received === 1 ? 'file' : 'files';
            setCompletionMsg(`Received ${completion.files_received} ${noun} successfully. You can find them in your receive folder.`);
            setShowCompletion(true);
          }
        });
      }),
      bridge.on('transfer:error', () => {
        bridge.getActiveTransfers().then((list) => setTransfers(list || []));
      }),
    ];

    return () => {
      unsubs.forEach((fn) => fn && fn());
    };
  }, [refreshAll]);

  const activeNavSection: NavSection =
    page === 'transfers' ? 'send' : page === 'received' ? 'receive' : page;

  const handleBrowseFiles = async () => {
    try {
      const picked = await bridge.selectFiles();
      if (picked && picked.length > 0) {
        setSelectedFiles((prev) => [...prev, ...picked]);
      }
    } catch (e) {
      showToast(String(e));
    }
  };

  const handleBrowseFolder = async () => {
    try {
      const picked = await bridge.selectFolder();
      if (picked && picked.length > 0) {
        setSelectedFiles((prev) => [...prev, ...picked]);
      }
    } catch (e) {
      showToast(String(e));
    }
  };

  const handleSend = async () => {
    if (selectedFiles.length === 0 || !selectedPeerID) return;
    setSending(true);
    try {
      await bridge.sendFiles(
        selectedPeerID,
        selectedFiles.map((f) => f.path)
      );
      setSelectedFiles([]);
      showToast('Transfer started.');
      const list = await bridge.getActiveTransfers();
      setTransfers(list || []);
    } catch (e) {
      showToast(String(e));
    } finally {
      setSending(false);
    }
  };

  const handleChangeReceiveDir = async () => {
    try {
      const dir = await bridge.selectReceiveFolder();
      if (dir) {
        setSettings((prev) => ({ ...prev, receive_directory: dir }));
        showToast('Receive folder updated.');
      }
    } catch (e) {
      showToast(String(e));
    }
  };

  const handleUpdateSetting = async (key: string, value: string) => {
    setSettings((prev) => ({ ...prev, [key]: value }));
    try {
      await bridge.updateSetting(key, value);
    } catch (e) {
      showToast(String(e));
    }
  };

  const handleChangeAppearance = (value: Appearance) => {
    setAppearance(value);
    void handleUpdateSetting('appearance', value);
  };

  const handleChangeAccentColor = (value: AccentColor) => {
    setAccentColor(value);
    void handleUpdateSetting('accent_color', value);
  };

  return (
    <div className="app-shell">
      <Sidebar
        activeSection={activeNavSection}
        onSelect={(sec) => setPage(sec)}
        networkStatus={networkStatus}
        incomingCount={incomingReqs.length}
      />

      <main className="main">
        {page === 'send' && (
          <Send
            peers={peers}
            selectedPeerID={selectedPeerID}
            onSelectPeer={setSelectedPeerID}
            onPairPeer={(p) => setPairingPeer(p)}
            selectedFiles={selectedFiles}
            onAddFiles={(fs) => setSelectedFiles((prev) => [...prev, ...fs])}
            onRemoveFile={(idx) => setSelectedFiles((prev) => prev.filter((_, i) => i !== idx))}
            onClearFiles={() => setSelectedFiles([])}
            onBrowseFiles={handleBrowseFiles}
            onBrowseFolder={handleBrowseFolder}
            onSend={handleSend}
            sending={sending}
            activeTransfers={transfers}
            onViewAllTransfers={() => setPage('transfers')}
            onPause={(id) => bridge.pauseTransfer(id)}
            onResume={(id) => bridge.resumeTransfer(id)}
            onCancel={(id) => bridge.cancelTransfer(id)}
          />
        )}

        {page === 'transfers' && (
          <AllTransfers
            transfers={transfers}
            onBack={() => setPage('send')}
            onPause={(id) => bridge.pauseTransfer(id)}
            onResume={(id) => bridge.resumeTransfer(id)}
            onCancel={(id) => bridge.cancelTransfer(id)}
          />
        )}

        {page === 'receive' && (
          <Receive
            requests={incomingReqs}
            receiveDir={settings['receive_directory'] || ''}
            askBeforeAccept={settings['auto_accept_trusted'] !== '1'}
            onToggleAsk={() =>
              handleUpdateSetting(
                'auto_accept_trusted',
                settings['auto_accept_trusted'] === '1' ? '0' : '1'
              )
            }
            onChangeFolder={handleChangeReceiveDir}
            onAccept={async (id) => {
              await bridge.acceptTransfer(id);
              setIncomingReqs((prev) => prev.filter((r) => r.transfer_id !== id));
              showToast('Transfer accepted.');
            }}
            onDecline={async (id) => {
              await bridge.rejectTransfer(id);
              setIncomingReqs((prev) => prev.filter((r) => r.transfer_id !== id));
              showToast('Transfer declined.');
            }}
            activeTransfers={transfers}
            onViewReceivedFiles={() => setPage('received')}
            onPause={(id) => bridge.pauseTransfer(id)}
            onCancel={(id) => bridge.cancelTransfer(id)}
          />
        )}

        {page === 'received' && (
          <ReceivedFiles
            transfers={transfers}
            receiveDir={settings['receive_directory'] || ''}
            onBack={() => setPage('receive')}
            onOpenFolder={() => bridge.openReceiveFolder()}
          />
        )}

        {page === 'settings' && (
          <Settings
            settings={settings}
            networkStatus={networkStatus}
            trustedDevices={trustedDevices}
            onUpdateSetting={handleUpdateSetting}
            onChangeReceiveDir={handleChangeReceiveDir}
            onRevokeTrust={async (id) => {
              await bridge.revokeTrust(id);
              setTrustedDevices((prev) => prev.filter((d) => d.device_id !== id));
              showToast('Device trust removed.');
            }}
            appearance={appearance}
            onChangeAppearance={handleChangeAppearance}
            accentColor={accentColor}
            onChangeAccentColor={handleChangeAccentColor}
          />
        )}
      </main>

      <PairingDialog
        peer={pairingPeer}
        onClose={() => setPairingPeer(null)}
        onPaired={(name) => {
          showToast(`Paired with ${name}.`);
          refreshAll();
        }}
      />

      <CompletionModal
        open={showCompletion}
        message={completionMsg}
        onClose={() => setShowCompletion(false)}
      />

      {toastMsg && <div className="toast">{toastMsg}</div>}
    </div>
  );
};
