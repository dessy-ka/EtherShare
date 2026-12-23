import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Toaster, ToastBar, toast } from 'react-hot-toast';
import { Sidebar, type NavSection } from './components/Sidebar';
import { PairingDialog, type PairingSession } from './components/PairingDialog';
import { CompletionModal } from './components/CompletionModal';
import { Send } from './pages/Send';
import { AllTransfers } from './pages/AllTransfers';
import { Receive } from './pages/Receive';
import { ReceivedFiles } from './pages/ReceivedFiles';
import { Settings, type ColorTheme, type Appearance } from './pages/Settings';
import { bridge } from './services/wailsBridge';
import { mergeSelection, rejectionMessage } from './utils/selection';
import { errorText } from './utils/errors';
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
type ThemeMode = 'classic' | 'palette';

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

  const [pairingSession, setPairingSession] = useState<PairingSession | null>(null);
  const [completionMsg, setCompletionMsg] = useState('');
  const [showCompletion, setShowCompletion] = useState(false);
  const [appearance, setAppearance] = useState<Appearance>('system');
  const [themeMode, setThemeMode] = useState<ThemeMode>('classic');
  const [colorTheme, setColorTheme] = useState<ColorTheme>('blue');

  const showToast = useCallback((msg: string) => {
    toast(msg, { duration: 3000 });
  }, []);

  // Adds chosen items to the send list, refusing ones that would be sent twice. The latest
  // list is kept in a ref so the toast is shown once, outside any state updater.
  const selectedFilesRef = useRef<SelectedFileInfo[]>([]);
  const addSelectedFiles = useCallback(
    (incoming: SelectedFileInfo[]) => {
      const { next, rejected } = mergeSelection(selectedFilesRef.current, incoming);
      selectedFilesRef.current = next;
      setSelectedFiles(next);
      const msg = rejectionMessage(rejected);
      if (msg) showToast(msg);
    },
    [showToast]
  );
  const replaceSelectedFiles = useCallback((next: SelectedFileInfo[]) => {
    selectedFilesRef.current = next;
    setSelectedFiles(next);
  }, []);

  // Which incoming request is being answered right now, so a double click can't send twice.
  const [busyRequestID, setBusyRequestID] = useState<string | null>(null);

  // Accept/decline: either way the request is settled or gone, so re-read the list instead of
  // guessing what it now looks like.
  const answerRequest = useCallback(
    async (id: string, action: () => Promise<unknown>, doneMessage: string) => {
      setBusyRequestID(id);
      try {
        await action();
        showToast(doneMessage);
      } catch (e) {
        showToast(String(e));
      }
      setIncomingReqs((await bridge.getIncomingRequests().catch(() => null)) || []);
      setBusyRequestID(null);
    },
    [showToast]
  );
  const acceptRequest = (id: string) =>
    answerRequest(id, () => bridge.acceptTransfer(id), 'Transfer accepted.');
  const declineRequest = (id: string) =>
    answerRequest(id, () => bridge.rejectTransfer(id), 'Transfer declined.');

  // Pause/resume/cancel: always show a refusal and always re-read the list, so a row never
  // keeps showing buttons for a state the backend has already left.
  const runTransferAction = useCallback(
    async (action: () => Promise<unknown>) => {
      try {
        await action();
      } catch (e) {
        showToast(String(e));
      }
      try {
        setTransfers((await bridge.getActiveTransfers()) || []);
      } catch {
        // ignore when running outside Wails
      }
    },
    [showToast]
  );
  const pauseTransfer = (id: string) => runTransferAction(() => bridge.pauseTransfer(id));
  const resumeTransfer = (id: string) => runTransferAction(() => bridge.resumeTransfer(id));
  const cancelTransfer = (id: string) => runTransferAction(() => bridge.cancelTransfer(id));

  // Classic light/dark appearance and the custom palette are separate theme systems.
  useEffect(() => {
    const root = document.documentElement;
    const systemPreference = window.matchMedia('(prefers-color-scheme: dark)');
    const applyTheme = () => {
      if (themeMode === 'palette') {
        root.setAttribute('data-theme', 'palette');
        root.setAttribute('data-palette', colorTheme);
        return;
      }

      const resolvedTheme = appearance === 'system'
        ? (systemPreference.matches ? 'dark' : 'light')
        : appearance;
      root.setAttribute('data-theme', resolvedTheme);
      root.removeAttribute('data-palette');
      root.removeAttribute('data-accent');
    };

    applyTheme();
    if (themeMode === 'palette' || appearance !== 'system') return;
    systemPreference.addEventListener('change', applyTheme);
    return () => systemPreference.removeEventListener('change', applyTheme);
  }, [appearance, colorTheme, themeMode]);

  const selectedPeerRef = useRef(selectedPeerID);
  selectedPeerRef.current = selectedPeerID;
  const pairingSessionRef = useRef<PairingSession | null>(null);
  pairingSessionRef.current = pairingSession;

  // However a pairing dialog goes away (Cancel, Escape, backdrop, success, being replaced),
  // the code it was showing must stop working and the backend must stop waiting on it.
  const pairingPeerID = pairingSession?.peer.device_id;
  const pairingMode = pairingSession?.mode;
  useEffect(() => {
    if (!pairingPeerID) return;
    return () => {
      void bridge.cancelPairing().catch(() => undefined);
    };
  }, [pairingPeerID, pairingMode]);
  const peersRef = useRef<PeerEndpoint[]>([]);
  peersRef.current = peers;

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
      if (!selectedPeerRef.current && p && p.length > 0) {
        setSelectedPeerID(p[0].device_id);
      }
      setTransfers(tr || []);
      setIncomingReqs(reqs || []);
      setTrustedDevices(td || []);
      const savedAppearance = cfg?.appearance;
      if (savedAppearance === 'system' || savedAppearance === 'light' || savedAppearance === 'dark') {
        setAppearance(savedAppearance);
      }
      const savedColorTheme = cfg?.color_theme || cfg?.accent_color;
      const hasSavedColorTheme = savedColorTheme === 'blue' || savedColorTheme === 'violet' || savedColorTheme === 'teal' || savedColorTheme === 'amber';
      if (hasSavedColorTheme) setColorTheme(savedColorTheme as ColorTheme);
      if (cfg?.theme_mode === 'classic' || cfg?.theme_mode === 'palette') {
        setThemeMode(cfg.theme_mode);
      } else {
        // Older installs that saved a full color theme keep using it; accent-only settings stay classic.
        setThemeMode(cfg?.color_theme && hasSavedColorTheme ? 'palette' : 'classic');
      }
      setSettings(cfg || {});
    } catch {
      // ignore when running outside Wails
    }
  }, []);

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
      bridge.on('transfer:updated', () =>
        bridge.getActiveTransfers().then((list) => setTransfers(list || []))
      ),
      bridge.on('transfer:request_withdrawn', () =>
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
                  // A finished file is not a finished transfer.
                  state: p.state === 'completed' ? t.state : p.state,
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
              (t) =>
                t.direction === 'send' &&
                (t.state === 'active' || t.state === 'queued' || t.state === 'preparing')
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
      bridge.on('transfer:error', (raw) => {
        const msg = (raw as { error?: string } | undefined)?.error;
        if (msg) toast(`Transfer failed: ${msg}`, { duration: 5000 });
        bridge.getActiveTransfers().then((list) => setTransfers(list || []));
      }),
      bridge.on('peer:pair_invite', (raw) => {
        const invite = raw as { peer_id?: string; peer_name?: string; expires_at?: string } | undefined;
        if (!invite?.peer_id) return;
        const known = peersRef.current.find((p) => p.device_id === invite.peer_id);
        const peer: PeerEndpoint = known || {
          device_id: invite.peer_id,
          device_name: invite.peer_name || invite.peer_id,
          addresses: [],
          port: 0,
          protocol_version: 1,
          sources: [],
          interface_index: 0,
          last_seen: new Date().toISOString(),
          state: 'available',
          trusted: false,
        };
        const open = pairingSessionRef.current;
        if (open) {
          // One pairing dialog at a time. The same computer sending a fresh invite
          // (its code expired and was regenerated) refreshes the open dialog; any
          // other invite is ignored, the backend has already told that computer we are busy.
          if (open.mode === 'enter' && open.peer.device_id === invite.peer_id) {
            setPairingSession({ ...open, expiresAt: invite.expires_at });
          }
          return;
        }
        setPairingSession({
          peer,
          mode: 'enter',
          expiresAt: invite.expires_at,
        });
      }),
      bridge.on('peer:paired', (raw) => {
        const paired = raw as { peer_id?: string; peer_name?: string } | undefined;
        if (paired?.peer_id && pairingSessionRef.current?.peer.device_id === paired.peer_id) {
          const name = paired.peer_name || pairingSessionRef.current.peer.device_name;
          setPairingSession(null);
          showToast(`Paired with ${name}.`);
        }
        bridge.getPeers().then((p) => setPeers(p || []));
        bridge.getTrustedDevices().then((d) => setTrustedDevices(d || []));
      }),
      bridge.on('transfer:paused', () => {
        bridge.getActiveTransfers().then((list) => setTransfers(list || []));
      }),
      // Only emitted when the other computer cancelled (a local cancel refreshes by itself).
      bridge.on('transfer:cancelled', (raw) => {
        const id = (raw as { transfer_id?: string } | undefined)?.transfer_id;
        bridge.getActiveTransfers().then((list) => {
          const all = list || [];
          setTransfers(all);
          const peerName = all.find((t) => t.id === id)?.peer_name;
          showToast(`${peerName || 'The other computer'} cancelled a transfer.`);
        });
      }),
      bridge.on('files:dropped', (raw) => {
        const dropped = raw as SelectedFileInfo[];
        if (dropped && dropped.length > 0) {
          addSelectedFiles(dropped);
        }
      }),
    ];

    return () => {
      unsubs.forEach((fn) => fn && fn());
    };
  }, [refreshAll, addSelectedFiles, showToast]);

  const activeNavSection: NavSection =
    page === 'transfers' ? 'send' : page === 'received' ? 'receive' : page;

  const handleBrowseFiles = async () => {
    try {
      const picked = await bridge.selectFiles();
      if (picked && picked.length > 0) {
        addSelectedFiles(picked);
      }
    } catch (e) {
      showToast(String(e));
    }
  };

  const handleBrowseFolder = async () => {
    try {
      const picked = await bridge.selectFolder();
      if (picked && picked.length > 0) {
        addSelectedFiles(picked);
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
      replaceSelectedFiles([]);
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
    setThemeMode('classic');
    void handleUpdateSetting('appearance', value);
    void handleUpdateSetting('theme_mode', 'classic');
  };

  const handleChangeColorTheme = (value: ColorTheme) => {
    setColorTheme(value);
    setThemeMode('palette');
    void handleUpdateSetting('color_theme', value);
    void handleUpdateSetting('theme_mode', 'palette');
  };

  return (
    <div className="app-shell">
      <Sidebar
        activeSection={activeNavSection}
        onSelect={(sec) => setPage(sec)}
        networkStatus={networkStatus}
        incomingRequests={incomingReqs}
        busyRequestID={busyRequestID}
        onAcceptRequest={acceptRequest}
        onDeclineRequest={declineRequest}
      />

      <main className="main">
        {page === 'send' && (
          <Send
            networkStatus={networkStatus}
            onRefreshDevices={() => {
              void refreshAll();
            }}
            peers={peers}
            selectedPeerID={selectedPeerID}
            onSelectPeer={setSelectedPeerID}
            onPairPeer={async (p) => {
              try {
                const res = await bridge.startPairing(p.device_id);
                setPairingSession({
                  peer: p,
                  mode: 'show',
                  code: res.code,
                  expiresAt: res.expires_at,
                });
              } catch (e) {
                showToast(errorText(e));
              }
            }}
            selectedFiles={selectedFiles}
            onAddFiles={addSelectedFiles}
            onRemoveFile={(idx) => replaceSelectedFiles(selectedFilesRef.current.filter((_, i) => i !== idx))}
            onClearFiles={() => replaceSelectedFiles([])}
            onBrowseFiles={handleBrowseFiles}
            onBrowseFolder={handleBrowseFolder}
            onSend={handleSend}
            sending={sending}
            activeTransfers={transfers}
            onViewAllTransfers={() => setPage('transfers')}
            onPause={pauseTransfer}
            onResume={resumeTransfer}
            onCancel={cancelTransfer}
          />
        )}

        {page === 'transfers' && (
          <AllTransfers
            transfers={transfers}
            onBack={() => setPage('send')}
            onPause={pauseTransfer}
            onResume={resumeTransfer}
            onRetry={async (id) => {
              try {
                await bridge.retryTransfer(id);
                showToast('Retrying transfer.');
                const list = await bridge.getActiveTransfers();
                setTransfers(list || []);
              } catch (e) {
                showToast(String(e));
              }
            }}
            onCancel={cancelTransfer}
          />
        )}

        {page === 'receive' && (
          <Receive
            receiveDir={settings['receive_directory'] || ''}
            askBeforeAccept={settings['auto_accept_trusted'] !== '1'}
            onToggleAsk={() =>
              handleUpdateSetting(
                'auto_accept_trusted',
                settings['auto_accept_trusted'] === '1' ? '0' : '1'
              )
            }
            onChangeFolder={handleChangeReceiveDir}
            activeTransfers={transfers}
            onViewReceivedFiles={() => setPage('received')}
            onPause={pauseTransfer}
            onResume={resumeTransfer}
            onCancel={cancelTransfer}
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
              try {
                await bridge.revokeTrust(id);
                setTrustedDevices((prev) => prev.filter((d) => d.device_id !== id));
                showToast('Device trust removed.');
              } catch (e) {
                showToast(String(e));
              }
            }}
            onClearHistory={async () => {
              try {
                await bridge.clearHistory();
                setTransfers((await bridge.getActiveTransfers()) || []);
                showToast('Transfer history cleared.');
              } catch (e) {
                showToast(String(e));
              }
            }}
            appearance={appearance}
            onChangeAppearance={handleChangeAppearance}
            themeMode={themeMode}
            colorTheme={colorTheme}
            onChangeColorTheme={handleChangeColorTheme}
          />
        )}
      </main>

      <PairingDialog
        key={pairingSession ? `${pairingSession.peer.device_id}-${pairingSession.mode}` : 'none'}
        session={pairingSession}
        onClose={() => setPairingSession(null)}
        onRegenerate={async (p) => {
          try {
            const res = await bridge.startPairing(p.device_id);
            setPairingSession((cur) =>
              cur && cur.peer.device_id === p.device_id && cur.mode === 'show'
                ? { ...cur, code: res.code, expiresAt: res.expires_at }
                : cur
            );
          } catch (e) {
            // The other computer is busy, declined, or gone: stop retrying and say why.
            setPairingSession((cur) => (cur && cur.peer.device_id === p.device_id ? null : cur));
            showToast(errorText(e));
          }
        }}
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

      <Toaster
        position="top-right"
        gutter={10}
        containerStyle={{ top: 18, right: 18 }}
        toastOptions={{
          duration: 3000,
          style: {
            background: 'var(--toast-surface)',
            color: 'var(--toast-text)',
            border: '1px solid var(--toast-border)',
            borderRadius: '12px',
            padding: '12px 15px',
            fontSize: 'var(--text-sm)',
            fontFamily: 'inherit',
            boxShadow: 'var(--toast-shadow)',
            maxWidth: 'min(420px, calc(100vw - 36px))',
          },
        }}
      >
        {(t) => <ToastBar toast={t} />}
      </Toaster>
    </div>
  );
};
