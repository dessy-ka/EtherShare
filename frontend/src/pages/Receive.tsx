import React from 'react';
import type { Transfer } from '../types/ethershare';
import { TransferRow } from '../components/TransferRow';
import { ArrowDownToLine, ArrowRight } from 'lucide-react';
import { EmptyState } from '../components/EmptyState';

interface ReceiveProps {
  receiveDir: string;
  askBeforeAccept: boolean;
  onToggleAsk: () => void;
  onChangeFolder: () => void;
  activeTransfers: Transfer[];
  onViewReceivedFiles: () => void;
  onPause: (id: string) => void;
  onResume: (id: string) => void;
  onCancel: (id: string) => void;
}

export const Receive: React.FC<ReceiveProps> = ({
  receiveDir,
  askBeforeAccept,
  onToggleAsk,
  onChangeFolder,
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
      {/* Incoming requests are answered from the card in the sidebar. */}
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

        <div className="muted" style={{ marginTop: 12 }}>
          New devices must be approved before sending. Requests appear in the sidebar.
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
