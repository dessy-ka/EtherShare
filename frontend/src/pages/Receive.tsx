import React from 'react';
import type { IncomingRequest, Transfer } from '../types/ethershare';
import { formatBytes } from '../utils/format';
import { TransferRow } from '../components/TransferRow';
import { ArrowDownToLine, ArrowRight, Check, Inbox, Laptop, X } from 'lucide-react';
import { EmptyState } from '../components/EmptyState';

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
  onResume: (id: string) => void;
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
  onResume,
  onCancel,
}) => {
  const incomingActive = activeTransfers.filter(
    (t) =>
      t.direction === 'receive' &&
      (t.state === 'active' || t.state === 'queued' || t.state === 'paused')
  );

  return (
    <div className="fade-in">
      <div className="receivegrid">
        {/* Incoming Transfer Requests (Section 7.5: no "New request" badge) */}
        <div className="panel">
          <div className="heading">Incoming transfers</div>
          <div className="muted">Review incoming requests before accepting files.</div>
          <div className={`stable-content-region ${requests.length === 0 ? 'is-empty' : 'has-items'}`}>
            {requests.length === 0 ? (
            <EmptyState
              compact
              icon={Inbox}
              title="No incoming transfers"
              description="When another device sends files to this computer, its request will appear here for you to review."
            />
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
          </div>
          <div className="muted" style={{ marginTop: 12 }}>New devices must be approved before sending.</div>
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
        <div className={`stable-content-region ${incomingActive.length === 0 ? 'is-empty' : 'has-items'}`}>
          {incomingActive.length === 0 ? (
          <EmptyState
            compact
            icon={ArrowDownToLine}
            title="No active transfers"
            description="Files being received will show their progress here."
          />
        ) : (
          incomingActive.map((t) => (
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
