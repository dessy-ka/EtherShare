import React, { useState } from 'react';
import type { NetworkStatus, TrustedDevice } from '../types/ethershare';
import { DiagnosticsPanel } from '../components/DiagnosticsPanel';

export type Appearance = 'system' | 'light' | 'dark';
export type AccentColor = 'blue' | 'violet' | 'teal' | 'amber';

interface SettingsProps {
  settings: Record<string, string>;
  networkStatus: NetworkStatus | null;
  trustedDevices: TrustedDevice[];
  onUpdateSetting: (key: string, value: string) => void;
  onChangeReceiveDir: () => void;
  onRevokeTrust: (deviceID: string) => void;
  appearance: Appearance;
  onChangeAppearance: (val: Appearance) => void;
  accentColor: AccentColor;
  onChangeAccentColor: (val: AccentColor) => void;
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
  accentColor,
  onChangeAccentColor,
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
                className="setting-input"
                type="text"
                value={settings['device_name'] || ''}
                onChange={(e) => onUpdateSetting('device_name', e.target.value)}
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
                className="setting-select"
                value={appearance}
                onChange={(e) => onChangeAppearance(e.target.value as Appearance)}

              >
                <option value="system">System default</option>
                <option value="light">Light</option>
                <option value="dark">Dark</option>
              </select>
            </div>
            <div className="settingrow accent-setting">
              <div>
                <strong>Accent color</strong>
                <small>Choose one of four colors</small>
              </div>
              <div className="accent-picker" role="group" aria-label="Accent color">
                {[
                  { value: 'blue', label: 'Blue', swatch: '#2563eb' },
                  { value: 'violet', label: 'Violet', swatch: '#6c4cd3' },
                  { value: 'teal', label: 'Teal', swatch: '#0b7f71' },
                  { value: 'amber', label: 'Amber', swatch: '#9a5b06' },
                ].map((color) => (
                  <button
                    key={color.value}
                    type="button"
                    className="accent-choice"
                    aria-label={color.label + ' accent'}
                    aria-pressed={accentColor === color.value}
                    title={color.label}
                    onClick={() => onChangeAccentColor(color.value as AccentColor)}
                  >
                    <span className="accent-swatch" style={{ backgroundColor: color.swatch }} />
                    <span>{color.label}</span>
                  </button>
                ))}
              </div>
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
              <b style={{ fontSize: 'var(--text-sm)' }}>Automatic</b>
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
              <span style={{ fontSize: 'var(--text-sm)' }}>0.7.0 (LFTP v1)</span>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
