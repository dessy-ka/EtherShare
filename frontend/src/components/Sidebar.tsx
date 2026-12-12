import React from 'react';
import { ArrowDownLeft, ArrowUpRight, Settings } from 'lucide-react';
import type { NetworkStatus } from '../types/ethershare';

export type NavSection = 'send' | 'receive' | 'settings';

interface SidebarProps {
  activeSection: NavSection;
  onSelect: (section: NavSection) => void;
  networkStatus: NetworkStatus | null;
  incomingCount: number;
}

export const Sidebar: React.FC<SidebarProps> = ({
  activeSection,
  onSelect,
  networkStatus,
  incomingCount,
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
        {incomingCount > 0 && <span className="nav-badge">{incomingCount}</span>}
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
      <div className="sidebottom">
        <span
          className={`network-indicator ${isReady ? 'connected' : isSearching ? 'searching' : 'offline'}`}
          aria-label={statusText}
          title={statusText}
        >
          <svg viewBox="0 0 24 24" aria-hidden="true">
            <path d="M8 3v3M16 3v3M7 6h10v5l-2 2H9l-2-2V6Z" />
            <path d="M10 9v1M14 9v1M12 13v2a3 3 0 0 0 6 0v-1" />
          </svg>
        </span>
        <span className="status-label">{statusText}</span>
        <div className="version">EtherShare {'\u00b7'} v1.0.0</div>
      </div>
    </aside>
  );
};
