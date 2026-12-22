import React, { useState } from 'react';
import type { NetworkStatus, PeerEndpoint, SelectedFileInfo, Transfer } from '../types/ethershare';
import { EmptyState } from '../components/EmptyState';
import { formatBytes } from '../utils/format';
import { FileTypeIcon } from '../components/FileTypeIcon';
import { Activity, ArrowRight, Check, FilePlus2, FolderPlus, Monitor, RefreshCw, Upload, X } from 'lucide-react';
import { TransferRow } from '../components/TransferRow';

interface SendProps {
  networkStatus: NetworkStatus | null;
  onRefreshDevices: () => void | Promise<void>;
  peers: PeerEndpoint[];
  selectedPeerID: string;
  onSelectPeer: (id: string) => void;
  onPairPeer: (peer: PeerEndpoint) => void;
  selectedFiles: SelectedFileInfo[];
  onAddFiles: (files: SelectedFileInfo[]) => void;
  onRemoveFile: (index: number) => void;
  onClearFiles: () => void;
  onBrowseFiles: () => void;
  onBrowseFolder: () => void;
  onSend: () => void;
  sending: boolean;
  activeTransfers: Transfer[];
  onViewAllTransfers: () => void;
  onPause: (id: string) => void;
  onResume: (id: string) => void;
  onCancel: (id: string) => void;
}

export const Send: React.FC<SendProps> = ({
  networkStatus,
  onRefreshDevices,
  peers,
  selectedPeerID,
  onSelectPeer,
  onPairPeer,
  selectedFiles,
  onAddFiles,
  onRemoveFile,
  onClearFiles,
  onBrowseFiles,
  onBrowseFolder,
  onSend,
  sending,
  activeTransfers,
  onViewAllTransfers,
  onPause,
  onResume,
  onCancel,
}) => {
  const [dragOver, setDragOver] = useState(false);
  const [refreshingDevices, setRefreshingDevices] = useState(false);

  const refreshDevices = async () => {
    setRefreshingDevices(true);
    try {
      await onRefreshDevices();
    } finally {
      setRefreshingDevices(false);
    }
  };
  const handleDrop = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragOver(false);
    // In Wails v3, native WindowFilesDropped provides full OS paths via files:dropped.
    // Only use DOM File.path if present (non-Wails fallback).
    const dropped = Array.from(e.dataTransfer.files || [])
      .filter((f) => Boolean((f as File & { path?: string }).path))
      .map((f) => ({
        path: (f as File & { path?: string }).path!,
        name: f.name,
        size: f.size,
        is_dir: false,
      }));
    if (dropped.length > 0) {
      onAddFiles(dropped);
    }
  };

  const totalSize = selectedFiles.reduce((acc, f) => acc + (f.size || 0), 0);
  const outgoingActive = activeTransfers.filter(
    (t) =>
      t.direction === 'send' &&
      (t.state === 'active' ||
        t.state === 'queued' ||
        t.state === 'preparing' ||
        t.state === 'paused')
  );
  const deviceEmptyCopy = (() => {
    switch (networkStatus?.status) {
      case 'ready':
        return {
          title: 'No devices found yet',
          description: 'Connect the other computer to Ethernet and keep EtherShare open on both devices.',
          showRefresh: true,
        };
      case 'no_cable':
        return {
          title: 'Connect an Ethernet cable',
          description: 'Connect both computers over Ethernet to find nearby EtherShare devices.',
          showRefresh: true,
        };
      case 'no_adapter':
        return {
          title: 'No Ethernet adapter found',
          description: 'Check that an Ethernet adapter is available and enabled on this computer.',
          showRefresh: true,
        };
      case 'no_address':
        return {
          title: 'Ethernet address unavailable',
          description: 'Check the Ethernet adapter settings, then refresh the device list.',
          showRefresh: true,
        };
      case 'error':
        return {
          title: 'Network discovery needs attention',
          description: networkStatus.error_message || 'Check your Ethernet connection, then try refreshing.',
          showRefresh: true,
        };
      default:
        return {
          title: 'Searching for nearby devices',
          description: 'Keep EtherShare open on both computers while they search over Ethernet.',
          showRefresh: networkStatus?.status !== 'searching',
        };
    }
  })();

  return (
    <div className="fade-in">
      <div className="stack">
        {/* Choose Device */}
        <div className="panel">
          <div className="heading">Choose Device</div>
          <div className={`stable-content-region device-list-region ${peers.length === 0 ? 'is-empty' : 'has-items'}`}>
            {peers.length === 0 ? (
            <EmptyState
              compact
              icon={Monitor}
              title={deviceEmptyCopy.title}
              description={deviceEmptyCopy.description}
              action={deviceEmptyCopy.showRefresh ? (
                <button
                  type="button"
                  className="secondary empty-state-refresh"
                  onClick={refreshDevices}
                  disabled={refreshingDevices}
                >
                  <RefreshCw
                    size={15}
                    className={refreshingDevices ? 'refresh-spinning' : ''}
                    aria-hidden="true"
                  />
                  {refreshingDevices ? 'Refreshing…' : 'Refresh devices'}
                </button>
              ) : undefined}
            />
          ) : (
            <div className="devices">
              {peers.map((p) => {
                const isSelected = p.device_id === selectedPeerID;
                const isOnline = p.state !== 'offline';
                return (
                  <div
                    key={p.device_id}
                    className={`device ${isSelected ? 'selected' : ''}`}
                    onClick={() => isOnline && onSelectPeer(p.device_id)}
                    aria-disabled={!isOnline}
                    style={isOnline ? undefined : { opacity: 0.6, cursor: 'not-allowed' }}
                  >
                    <div className="deviceicon">
                      <Monitor size={19} strokeWidth={1.9} aria-hidden="true" />
                    </div>
                    <div className="deviceinfo">
                      <div className="devicename">{p.device_name}</div>
                      <div className="devicestatus">
                        <span className={`dot ${isOnline ? '' : 'offline'}`} />
                        {isOnline ? (p.trusted ? 'Online · Trusted' : 'Online') : 'Offline'}
                      </div>
                      <button
                        type="button"
                        className="pair-btn"
                        onClick={(e) => {
                          e.stopPropagation();
                          onPairPeer(p);
                        }}
                      >
                        {p.trusted ? 'Paired' : 'Pair'}
                      </button>
                    </div>
                    <div className="check">{isSelected && <Check size={17} strokeWidth={2.2} aria-hidden="true" />}</div>
                  </div>
                );
              })}
            </div>
          )}
          </div>
        </div>

        {/* Choose What to Send */}
        <div className="panel">
          <div className="choosehead">
            <div className="heading">Choose what to send</div>
            {selectedFiles.length > 0 && (
              <div style={{ display: 'flex', gap: 8 }}>
                <button type="button" className="secondary" onClick={onBrowseFolder}>
                  <FolderPlus size={16} aria-hidden="true" /> Add folder
                </button>
                <button type="button" className="primary" onClick={onBrowseFiles}>
                  <FilePlus2 size={16} aria-hidden="true" /> Choose files
                </button>
              </div>
            )}
          </div>

          <div
            data-file-drop-target=""
            className={`drop ${dragOver ? 'over' : ''}`}
            onDragOver={(e) => {
              e.preventDefault();
              setDragOver(true);
            }}
            onDragLeave={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node)) {
                setDragOver(false);
              }
            }}
            onDrop={handleDrop}
          >
            {selectedFiles.length === 0 ? (
              <div className="empty">
                <div className="uploadicon">
                  <Upload size={22} strokeWidth={1.9} aria-hidden="true" />
                </div>
                <strong>Drag files here</strong>
                <p>or browse your computer to select files or folders</p>
                <div style={{ display: 'flex', gap: 8 }}>
                  <button type="button" className="primary" onClick={onBrowseFiles}>
                    <FilePlus2 size={16} aria-hidden="true" /> Choose files
                  </button>
                  <button type="button" className="secondary" onClick={onBrowseFolder}>
                    <FolderPlus size={16} aria-hidden="true" /> Choose folder
                  </button>
                </div>
              </div>
            ) : (
              <div className="files">
                {selectedFiles.map((f, idx) => (
                  <div key={`${f.path}-${idx}`} className="filerow">
                    <div className="fileicon">
                      <FileTypeIcon name={f.name} isDirectory={f.is_dir} />
                    </div>
                    <div className="filemeta">
                      <strong title={f.name}>{f.name}</strong>
                      <small>{f.is_dir ? 'Folder' : formatBytes(f.size)}</small>
                    </div>
                    <button
                      type="button"
                      className="remove"
                      aria-label="Remove file"
                      onClick={() => onRemoveFile(idx)}
                    >
                      <X size={16} strokeWidth={2} aria-hidden="true" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          <div style={{ marginTop: 12 }}>
            <div className="muted">
              {selectedFiles.length > 0
                ? `${selectedFiles.length} item(s) selected · ${formatBytes(totalSize)}`
                : 'No files selected'}
            </div>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 12, marginTop: 8 }}>
              {selectedFiles.length > 0 ? (
                <button type="button" className="linkbutton" style={{ marginLeft: -5 }} onClick={onClearFiles}>
                  Clear selection
                </button>
              ) : (
                <span />
              )}
              <button
                type="button"
                className="primary"
                disabled={
                  sending ||
                  selectedFiles.length === 0 ||
                  !selectedPeerID ||
                  peers.find((p) => p.device_id === selectedPeerID)?.state === 'offline'
                }
                onClick={onSend}
              >
                {sending ? (
                  'Preparing transfer\u2026'
                ) : (
                  <>Send files <ArrowRight size={16} aria-hidden="true" /></>
                )}
              </button>
            </div>
          </div>
        </div>
      </div>

      {/* Active Transfers Preview */}
      <div className="panel transferpanel">
        <div className="transferhead">
          <div className="heading">Active Transfers</div>
          <button type="button" className="linkbutton" onClick={onViewAllTransfers}>
            View all transfers <ArrowRight size={15} aria-hidden="true" />
          </button>
        </div>
        <div className="muted">Transfers currently in progress.</div>
        <div className={`stable-content-region ${outgoingActive.length === 0 ? 'is-empty' : 'has-items'}`}>
          {outgoingActive.length === 0 ? (
          <EmptyState
            compact
            icon={Activity}
            title="No active transfers"
            description="Transfers you send will show their progress here."
          />
        ) : (
          outgoingActive.slice(0, 3).map((t) => (
            <TransferRow
              key={t.id}
              transfer={t}
              onPause={onPause}
              onResume={onResume}
              onCancel={onCancel}
            />
          ))
          )}
        </div>
      </div>
    </div>
  );
};
