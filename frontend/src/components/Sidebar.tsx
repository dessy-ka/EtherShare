import React from 'react';
import { ArrowDownLeft, ArrowUpRight, Check, Settings, X } from 'lucide-react';
import type { IncomingRequest, NetworkStatus } from '../types/ethershare';
import { formatBytes } from '../utils/format';

export type NavSection = 'send' | 'receive' | 'settings';

interface SidebarProps {
  activeSection: NavSection;
  onSelect: (section: NavSection) => void;
  networkStatus: NetworkStatus | null;
  incomingRequests: IncomingRequest[];
  busyRequestID: string | null;
  onAcceptRequest: (transferID: string) => void;
  onDeclineRequest: (transferID: string) => void;
}

export const Sidebar: React.FC<SidebarProps> = ({
  activeSection,
  onSelect,
  networkStatus,
  incomingRequests,
  busyRequestID,
  onAcceptRequest,
  onDeclineRequest,
}) => {
  const isReady = networkStatus?.status === 'ready';
  const isSearching = !networkStatus || networkStatus.status === 'searching';
  const statusText = isReady
    ? 'Ethernet connected'
    : isSearching
      ? 'Checking Ethernet\u2026'
      : networkStatus?.status === 'no_cable'
        ? 'Cable disconnected'
        : 'No Ethernet link';

  const front = incomingRequests[0];

  return (
    <aside className="side">
      <div className="brand">
        <img className="mark" src="/ethershare-logo.png" alt="" aria-hidden="true" />
        <span className="brandname">EtherShare</span>
      </div>
      <button
        type="button"
        className={`nav ${activeSection === 'send' ? 'active' : ''}`}
        onClick={() => onSelect('send')}
      >
        <span className="ico">
          <ArrowUpRight size={18} strokeWidth={1.9} aria-hidden="true" />
        </span>
        <span>Send</span>
      </button>
      <button
        type="button"
        className={`nav ${activeSection === 'receive' ? 'active' : ''}`}
        onClick={() => onSelect('receive')}
      >
        <span className="ico">
          <ArrowDownLeft size={18} strokeWidth={1.9} aria-hidden="true" />
        </span>
        <span>Receive</span>
      </button>
      <button
        type="button"
        className={`nav ${activeSection === 'settings' ? 'active' : ''}`}
        onClick={() => onSelect('settings')}
      >
        <span className="ico">
          <Settings size={18} strokeWidth={1.9} aria-hidden="true" />
        </span>
        <span>Settings</span>
      </button>
      {front && (
        <div className="sidebar-incoming-stack" role="region" aria-label="Incoming transfers" aria-live="polite">
          {/* Cards waiting behind the front one are only decoration. */}
          {incomingRequests.length > 2 && <div className="sidebar-incoming-layer depth-2" aria-hidden="true" />}
          {incomingRequests.length > 1 && <div className="sidebar-incoming-layer depth-1" aria-hidden="true" />}
          <div key={front.transfer_id} className="sidebar-incoming-card">
            <div className="sidebar-incoming-head">
              <span className="sidebar-incoming-icon" aria-hidden="true">
                <ArrowDownLeft size={14} strokeWidth={2.2} />
              </span>
              <span className="sidebar-incoming-title">Incoming</span>
              {incomingRequests.length > 1 && (
                <span className="sidebar-incoming-more" title={`${incomingRequests.length - 1} more waiting`}>
                  +{incomingRequests.length - 1}
                </span>
              )}
            </div>
            <div className="sidebar-incoming-sender" title={front.sender_name}>
              {front.sender_name}
            </div>
            <div className="sidebar-incoming-meta">
              {front.file_count} {front.file_count === 1 ? 'file' : 'files'} {'\u00b7'} {formatBytes(front.total_size)}
              {front.trusted ? ' \u00b7 Trusted' : ''}
            </div>
            {front.file_names && front.file_names.length > 0 && (
              <div className="sidebar-incoming-files" title={front.file_names.join(', ')}>
                {front.file_names.join(', ')}
              </div>
            )}
            <div className="sidebar-incoming-actions">
              <button
                type="button"
                className="sidebar-btn-accept"
                disabled={busyRequestID === front.transfer_id}
                onClick={() => onAcceptRequest(front.transfer_id)}
              >
                <Check size={13} strokeWidth={2.4} aria-hidden="true" />
                <span>Accept</span>
              </button>
              <button
                type="button"
                className="sidebar-btn-decline"
                disabled={busyRequestID === front.transfer_id}
                onClick={() => onDeclineRequest(front.transfer_id)}
              >
                <X size={13} strokeWidth={2.4} aria-hidden="true" />
                <span>Decline</span>
              </button>
            </div>
          </div>
        </div>
      )}
      <div className="sidebottom">
        <span
          className={`network-indicator ${isReady ? 'connected' : isSearching ? 'searching' : 'offline'}`}
          aria-label={statusText}
          title={statusText}
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            {/* The drawing spans x 7-18, y 3-18; this moves its middle (12.5, 10.5) onto the middle of the 24x24 box so it sits in the centre of the pulse ring. */}
            <g transform="translate(-0.5 1.5)">
              <path d="M8 3v3M16 3v3M7 6h10v5l-2 2H9l-2-2V6Z" />
              <path d="M10 9v1M14 9v1M12 13v2a3 3 0 0 0 6 0v-1" />
            </g>
          </svg>
        </span>
        <span className="status-label">{statusText}</span>
        <div className="version">EtherShare {'\u00b7'} v1.1.0</div>
      </div>
    </aside>
  );
};
