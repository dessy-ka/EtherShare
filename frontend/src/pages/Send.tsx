import React, { useState } from 'react';
import type { PeerEndpoint, SelectedFileInfo, Transfer } from '../types/ethershare';
import { formatBytes } from '../utils/format';
import { FileTypeIcon } from '../components/FileTypeIcon';
import { ArrowRight, Check, FilePlus2, FolderPlus, Monitor, Upload, X } from 'lucide-react';
import { TransferRow } from '../components/TransferRow';

interface SendProps {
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
    (t) => t.direction === 'send' && (t.state === 'active' || t.state === 'queued')
  );

  return (
    <div className="fade-in">
      <div className="stack">
        {/* Choose Device */}
        <div className="panel">
          <div className="heading">Choose Device</div>
          {peers.length === 0 ? (
            <div className="muted" style={{ marginTop: 10 }}>
              Searching for nearby computers running EtherShare over Ethernet…
            </div>
          ) : (
            <div className="devices">
              {peers.map((p) => {
                const isSelected = p.device_id === selectedPeerID;
                const isOnline = p.state !== 'offline';
                return (
                  <div
                    key={p.device_id}
                    className={`device ${isSelected ? 'selected' : ''}`}
                    onClick={() => onSelectPeer(p.device_id)}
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

          <div className="transferhead" style={{ marginTop: 12 }}>
            <span className="muted">
              {selectedFiles.length > 0
                ? `${selectedFiles.length} item(s) selected · ${formatBytes(totalSize)}`
                : 'No files selected'}
            </span>
            {selectedFiles.length > 0 && (
              <button type="button" className="linkbutton" onClick={onClearFiles}>
                Clear selection
              </button>
            )}
          </div>

          <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 12 }}>
            <button
              type="button"
              className="primary"
              disabled={sending || selectedFiles.length === 0 || !selectedPeerID}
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

      {/* Active Transfers Preview */}
      <div className="panel transferpanel">
        <div className="transferhead">
          <div className="heading">Active Transfers</div>
          <button type="button" className="linkbutton" onClick={onViewAllTransfers}>
            View all transfers <ArrowRight size={15} aria-hidden="true" />
          </button>
        </div>
        <div className="muted">Transfers currently in progress.</div>
        {outgoingActive.length === 0 ? (
          <div className="muted" style={{ marginTop: 12 }}>
            No active outgoing transfers.
          </div>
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
  );
};
