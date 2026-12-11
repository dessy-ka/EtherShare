import React from 'react';
import type { Transfer } from '../types/ethershare';
import { formatBytes, formatETA, formatSpeed } from '../utils/format';
import { FileTypeIcon } from './FileTypeIcon';
import { Folder, Pause, Play, RotateCcw, X } from 'lucide-react';

interface TransferRowProps {
  transfer: Transfer;
  onPause?: (id: string) => void;
  onResume?: (id: string) => void;
  onRetry?: (id: string) => void;
  onCancel?: (id: string) => void;
  showActions?: boolean;
}

export const TransferRow: React.FC<TransferRowProps> = ({
  transfer,
  onPause,
  onResume,
  onRetry,
  onCancel,
  showActions = true,
}) => {
  const isActive = transfer.state === 'active';
  const title =
    transfer.files && transfer.files.length === 1
      ? transfer.files[0].name
      : transfer.files && transfer.files.length > 1
        ? `${transfer.files[0].name} + ${transfer.files.length - 1} more`
        : 'File transfer';

  const verb =
    transfer.direction === 'send'
      ? isActive
        ? `Sending to ${transfer.peer_name}`
        : transfer.state === 'preparing'
          ? `Preparing to send to ${transfer.peer_name}`
          : transfer.state === 'queued'
            ? `Queued for ${transfer.peer_name}`
            : `Sent to ${transfer.peer_name}`
      : isActive
        ? `Receiving from ${transfer.peer_name}`
        : `From ${transfer.peer_name}`;

  const pct = Math.min(100, Math.max(0, Math.round(transfer.percentage || 0)));

  return (
    <div className="transfer">
      <div className="transfericon">
        {transfer.files && transfer.files.length > 1 ? (
          <Folder size={19} strokeWidth={1.9} aria-hidden="true" />
        ) : (
          <FileTypeIcon name={title} />
        )}
      </div>
      <div className="transferbody">
        <div className="transfername">{title}</div>
        <div className="transferdest">{verb}</div>

        {isActive && (
          <div className="bar">
            <span style={{ width: `${pct}%` }} />
          </div>
        )}

        <div className="metrics">
          {isActive ? (
            <span>
              <b>{formatBytes(transfer.transferred_bytes)}</b> of {formatBytes(transfer.total_bytes)}{' '}
              {transfer.direction === 'receive' ? 'received' : 'transferred'} ({pct}%)
            </span>
          ) : (
            <>
              <span>
                <b>{formatBytes(transfer.total_bytes)}</b>
              </span>
              {transfer.error_message && <span>{transfer.error_message}</span>}
            </>
          )}
        </div>

        {showActions &&
          (isActive ||
            transfer.state === 'paused' ||
            transfer.state === 'queued' ||
            transfer.state === 'preparing' ||
            ((transfer.state === 'failed' || transfer.state === 'interrupted') &&
              transfer.direction === 'receive' &&
              !!onResume) ||
            ((transfer.state === 'failed' || transfer.state === 'interrupted') &&
              transfer.direction === 'send' &&
              !!onRetry)) && (
            <div className="row-actions">
              {isActive && onPause && (
                <button type="button" className="mini-btn" onClick={() => onPause(transfer.id)}>
                  <Pause size={14} aria-hidden="true" /> Pause
                </button>
              )}
              {(transfer.state === 'paused' ||
                ((transfer.state === 'failed' || transfer.state === 'interrupted') &&
                  transfer.direction === 'receive')) &&
                onResume && (
                <button type="button" className="mini-btn" onClick={() => onResume(transfer.id)}>
                  <Play size={14} aria-hidden="true" /> Resume
                </button>
              )}
              {(transfer.state === 'failed' || transfer.state === 'interrupted') &&
                transfer.direction === 'send' &&
                onRetry && (
                  <button type="button" className="mini-btn" onClick={() => onRetry(transfer.id)}>
                    <RotateCcw size={14} aria-hidden="true" /> Retry
                  </button>
                )}
              {(isActive ||
                transfer.state === 'paused' ||
                transfer.state === 'queued' ||
                transfer.state === 'preparing') &&
                onCancel && (
                <button type="button" className="mini-btn" onClick={() => onCancel(transfer.id)}>
                  <X size={14} aria-hidden="true" /> Cancel
                </button>
              )}
            </div>
          )}
      </div>

      {/* Section 7.3: Active rows prioritize operational metrics; no Sending/Receiving pills */}
      {isActive ? (
        <div className="transferstats">
          <strong>{formatSpeed(transfer.speed_bps)}</strong>
          <small>{formatETA(transfer.eta_seconds)}</small>
        </div>
      ) : (
        <span
          className={`status ${
            transfer.state === 'completed'
              ? 'done'
              : transfer.state === 'failed' || transfer.state === 'cancelled'
                ? 'failed'
                : ''
          }`}
        >
          {transfer.state === 'preparing'
            ? `Preparing ${pct}%`
            : transfer.state.charAt(0).toUpperCase() + transfer.state.slice(1)}
        </span>
      )}
    </div>
  );
};
