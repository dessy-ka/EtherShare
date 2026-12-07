import React from 'react';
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
      ? 'Checking Ethernet…'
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
        <span className="ico">↗</span>
        <span>Send</span>
      </button>

      <button
        type="button"
        className={`nav ${activeSection === 'receive' ? 'active' : ''}`}
        onClick={() => onSelect('receive')}
      >
        <span className="ico">↙</span>
        <span>Receive</span>
        {incomingCount > 0 && <span className="nav-badge">{incomingCount}</span>}
      </button>

      <button
        type="button"
        className={`nav ${activeSection === 'settings' ? 'active' : ''}`}
        onClick={() => onSelect('settings')}
      >
        <span className="ico">⚙</span>
        <span>Settings</span>
      </button>

      <div className="sidebottom">
        <span className={`dot ${isReady ? '' : isSearching ? 'warn' : 'offline'}`} />
        <span>{statusText}</span>
        <div className="version">EtherShare · v0.7</div>
      </div>
    </aside>
  );
};
