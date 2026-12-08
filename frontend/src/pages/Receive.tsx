import React from 'react';
import type { IncomingRequest, Transfer } from '../types/ethershare';
import { formatBytes } from '../utils/format';
import { TransferRow } from '../components/TransferRow';
import { ArrowRight, Check, Laptop, X } from 'lucide-react';

interface ReceiveProps {
  requests: IncomingRequest[];
  receiveDir: string;
  askBeforeAccept: boolean;
  onToggleAsk: () => void;
  onChangeFolder: () => void;
  onAccept: (transferID: string) => void;
  onDecline: (transferID: string) => void;
  activeTransfers: Transfer[];
  onViewReceivedFiles: () => void;
  onPause: (id: string) => void;
  onCancel: (id: string) => void;
}

export const Receive: React.FC<ReceiveProps> = ({
  requests,
  receiveDir,
  askBeforeAccept,
  onToggleAsk,
  onChangeFolder,
  onAccept,
  onDecline,
  activeTransfers,
  onViewReceivedFiles,
  onPause,
  onCancel,
}) => {
  const incomingActive = activeTransfers.filter(
    (t) => t.direction === 'receive' && (t.state === 'active' || t.state === 'queued')
  );

  return (
    <div className="fade-in">
      <div className="receivegrid">
        {/* Incoming Transfer Requests (Section 7.5: no "New request" badge) */}
        <div className="panel">
          <div className="heading">Incoming transfers</div>
          <div className="muted">Files sent to this computer will appear here.</div>

          {requests.length === 0 ? (
            <div className="muted" style={{ marginTop: 16 }}>
              No pending incoming requests.
            </div>
          ) : (
            requests.map((req) => (
              <div key={req.transfer_id} className="request">
                <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                  <div className="deviceicon">
                    <Laptop size={19} strokeWidth={1.9} aria-hidden="true" />
                  </div>
                  <div>
                    <b style={{ fontSize: 'var(--text-sm)' }}>{req.sender_name}</b>
                    <div className="muted">
                      {req.file_count} file(s) · {formatBytes(req.total_size)}
                      {req.trusted ? ' · Trusted' : ''}
                    </div>
                  </div>
                </div>
                {req.file_names && req.file_names.length > 0 && (
                  <div className="muted" style={{ marginTop: 12 }}>
                    {req.file_names.join(' · ')}
                  </div>
                )}
                <div className="requestactions">
                  <button
                    type="button"
                    className="primary"
                    onClick={() => onAccept(req.transfer_id)}
                  >
                    <Check size={16} aria-hidden="true" /> Accept transfer
                  </button>
                  <button
                    type="button"
                    className="secondary"
                    onClick={() => onDecline(req.transfer_id)}
                  >
                    <X size={16} aria-hidden="true" /> Decline
                  </button>
                </div>
              </div>
            ))
          )}

          <div className="muted" style={{ marginTop: 12 }}>
            New devices must be approved before sending.
          </div>
        </div>

        {/* Receiving Status */}
        <div className="panel">
          <div className="heading">Receiving status</div>
          <div className="muted">Your computer is ready to receive files.</div>

          <div className="settingrow">
            <div>
              <strong>Save incoming files to</strong>
              <small>{receiveDir || 'Downloads / EtherShare'}</small>
            </div>
            <button type="button" className="secondary" onClick={onChangeFolder}>
              Change
            </button>
          </div>

          <div className="settingrow">
            <div>
              <strong>Ask before accepting</strong>
              <small>Approve every incoming transfer</small>
            </div>
            <button
              type="button"
              aria-label="Toggle ask before accepting"
              className={`toggle ${askBeforeAccept ? '' : 'off'}`}
              onClick={onToggleAsk}
            />
          </div>
        </div>
      </div>

      {/* Active Incoming Transfers */}
      <div className="panel transferpanel">
        <div className="transferhead">
          <div className="heading">Active Transfers</div>
          <button type="button" className="linkbutton" onClick={onViewReceivedFiles}>
            View received files <ArrowRight size={15} aria-hidden="true" />
          </button>
        </div>
        <div className="muted">Transfers currently being received.</div>
        {incomingActive.length === 0 ? (
          <div className="muted" style={{ marginTop: 12 }}>
            No active incoming transfers.
          </div>
        ) : (
          incomingActive.map((t) => (
            <TransferRow
              key={t.id}
              transfer={t}
              onPause={onPause}
              onCancel={onCancel}
            />
          ))
        )}
      </div>
    </div>
  );
};
