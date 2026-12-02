import React, { useState } from 'react';
import type { NetworkStatus, TrustedDevice } from '../types/ethershare';
import { DiagnosticsPanel } from '../components/DiagnosticsPanel';

interface SettingsProps {
  settings: Record<string, string>;
  networkStatus: NetworkStatus | null;
  trustedDevices: TrustedDevice[];
  onUpdateSetting: (key: string, value: string) => void;
  onChangeReceiveDir: () => void;
  onRevokeTrust: (deviceID: string) => void;
  appearance: 'system' | 'light' | 'dark';
  onChangeAppearance: (val: 'system' | 'light' | 'dark') => void;
}

type SettingsTab = 'general' | 'network' | 'devices' | 'storage' | 'about';

export const Settings: React.FC<SettingsProps> = ({
  settings,
  networkStatus,
  trustedDevices,
  onUpdateSetting,
  onChangeReceiveDir,
  onRevokeTrust,
  appearance,
  onChangeAppearance,
}) => {
  const [tab, setTab] = useState<SettingsTab>('general');
  const [showDiagnostics, setShowDiagnostics] = useState(false);

  const launchAtStartup = settings['start_with_windows'] === '1';
  const showNotifications = settings['show_notifications'] !== '0';

  return (
    <div className="fade-in settinggrid">
      <div className="panel settingsmenu">
        <div className={tab === 'general' ? 'active' : ''} onClick={() => setTab('general')}>
          General
        </div>
        <div className={tab === 'network' ? 'active' : ''} onClick={() => setTab('network')}>
          Network
        </div>
        <div className={tab === 'devices' ? 'active' : ''} onClick={() => setTab('devices')}>
          Trusted devices
        </div>
        <div className={tab === 'storage' ? 'active' : ''} onClick={() => setTab('storage')}>
          Storage
        </div>
        <div className={tab === 'about' ? 'active' : ''} onClick={() => setTab('about')}>
          About
        </div>
      </div>

      <div className="panel">
        {tab === 'general' && (
          <div>
            <div className="heading">General settings</div>

            <div className="settingrow">
              <div>
                <strong>Device name</strong>
                <small>Name shown to nearby computers</small>
              </div>
              <input
                type="text"
                value={settings['device_name'] || ''}
                onChange={(e) => onUpdateSetting('device_name', e.target.value)}
                style={{
                  padding: '6px 10px',
                  borderRadius: 7,
                  border: '1px solid var(--border-panel)',
                  background: 'var(--bg-input)',
                  color: 'var(--text-primary)',
                  fontSize: 11,
                }}
              />
            </div>

            <div className="settingrow">
              <div>
                <strong>Launch at startup</strong>
                <small>Open EtherShare when you sign in</small>
              </div>
              <button
                type="button"
                className={`toggle ${launchAtStartup ? '' : 'off'}`}
                onClick={() => onUpdateSetting('start_with_windows', launchAtStartup ? '0' : '1')}
              />
            </div>

            <div className="settingrow">
              <div>
                <strong>Desktop notifications</strong>
                <small>Get notified when transfers finish</small>
              </div>
              <button
                type="button"
                className={`toggle ${showNotifications ? '' : 'off'}`}
                onClick={() => onUpdateSetting('show_notifications', showNotifications ? '0' : '1')}
              />
            </div>

            <div className="settingrow">
              <div>
                <strong>Appearance</strong>
                <small>Choose how EtherShare looks</small>
              </div>
              <select
                value={appearance}
                onChange={(e) => onChangeAppearance(e.target.value as 'system' | 'light' | 'dark')}
                style={{
                  padding: '6px 10px',
                  borderRadius: 7,
                  border: '1px solid var(--border-panel)',
                  background: 'var(--bg-input)',
                  color: 'var(--text-primary)',
                  fontSize: 11,
                }}
              >
                <option value="system">System default</option>
                <option value="light">Light</option>
                <option value="dark">Dark</option>
              </select>
            </div>
          </div>
        )}

        {tab === 'network' && (
          <div>
            <div className="heading">Network</div>

            <div className="settingrow">
              <div>
                <strong>Preferred connection</strong>
                <small>Automatically use a physical Ethernet adapter</small>
              </div>
              <b style={{ fontSize: 11 }}>Automatic</b>
            </div>

            <div className="settingrow">
              <div>
                <strong>Current connection</strong>
                <small>
                  {networkStatus?.selected_adapter
                    ? `${networkStatus.selected_adapter.interface_alias} · ${
                        networkStatus.selected_adapter.media_connected ? 'Connected' : 'Disconnected'
                      }`
                    : networkStatus?.error_message || 'No adapter selected'}
                </small>
              </div>
              <span className={`status ${networkStatus?.status === 'ready' ? 'done' : 'failed'}`}>
                {networkStatus?.status === 'ready' ? 'Ready' : 'Unavailable'}
              </span>
            </div>

            <div className="settingrow">
              <div>
                <strong>Diagnostics</strong>
                <small>Inspect adapter flags, link-local addresses, discovery, listener &amp; firewall</small>
              </div>
              <button
                type="button"
                className="secondary"
                onClick={() => setShowDiagnostics((v) => !v)}
              >
                {showDiagnostics ? 'Hide diagnostics' : 'Show diagnostics'}
              </button>
            </div>

            {showDiagnostics && <DiagnosticsPanel />}
          </div>
        )}

        {tab === 'devices' && (
          <div>
            <div className="heading">Trusted devices</div>
            {trustedDevices.length === 0 ? (
              <div className="muted" style={{ marginTop: 12 }}>
                No paired devices yet. Pair with a computer from the Send tab.
              </div>
            ) : (
              trustedDevices.map((td) => (
                <div key={td.device_id} className="settingrow">
                  <div>
                    <strong>{td.device_name}</strong>
                    <small>Fingerprint: {td.fingerprint.slice(0, 16)}…</small>
                  </div>
                  <button
                    type="button"
                    className="secondary"
                    onClick={() => onRevokeTrust(td.device_id)}
                  >
                    Remove
                  </button>
                </div>
              ))
            )}
          </div>
        )}

        {tab === 'storage' && (
          <div>
            <div className="heading">Storage</div>
            <div className="settingrow">
              <div>
                <strong>Default download folder</strong>
                <small>{settings['receive_directory'] || 'Downloads / EtherShare'}</small>
              </div>
              <button type="button" className="secondary" onClick={onChangeReceiveDir}>
                Change folder
              </button>
            </div>
          </div>
        )}

        {tab === 'about' && (
          <div>
            <div className="heading">About EtherShare</div>
            <div className="muted">Simple, direct peer-to-peer file transfers over Ethernet.</div>
            <div className="settingrow">
              <strong>Application version</strong>
              <span style={{ fontSize: 11 }}>0.7.0 (LFTP v1)</span>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
