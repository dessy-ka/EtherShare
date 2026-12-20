import React, { useEffect, useState } from 'react';
import type { NetworkStatus, TrustedDevice } from '../types/ethershare';
import { DiagnosticsPanel } from '../components/DiagnosticsPanel';
import { AppearanceDropdown } from '../components/AppearanceDropdown';
import { HardDrive, Info, Laptop, Network, SlidersHorizontal } from 'lucide-react';

export type Appearance = 'system' | 'light' | 'dark';
export type ColorTheme = 'blue' | 'violet' | 'teal' | 'amber';
export type ThemeMode = 'classic' | 'palette';

interface SettingsProps {
  settings: Record<string, string>;
  networkStatus: NetworkStatus | null;
  trustedDevices: TrustedDevice[];
  onUpdateSetting: (key: string, value: string) => void;
  onChangeReceiveDir: () => void;
  onRevokeTrust: (deviceID: string) => void;
  onClearHistory: () => Promise<void>;
  appearance: Appearance;
  onChangeAppearance: (val: Appearance) => void;
  themeMode: ThemeMode;
  colorTheme: ColorTheme;
  onChangeColorTheme: (val: ColorTheme) => void;
}

type SettingsTab = 'general' | 'network' | 'devices' | 'storage' | 'about';

export const Settings: React.FC<SettingsProps> = ({
  settings,
  networkStatus,
  trustedDevices,
  onUpdateSetting,
  onChangeReceiveDir,
  onRevokeTrust,
  onClearHistory,
  appearance,
  onChangeAppearance,
  themeMode,
  colorTheme,
  onChangeColorTheme,
}) => {
  const [tab, setTab] = useState<SettingsTab>('general');
  const [showDiagnostics, setShowDiagnostics] = useState(false);

  // Edit locally and save once on blur/Enter: saving per keystroke broadcast half-typed
  // names to other computers and could persist an empty name.
  const savedName = settings['device_name'] || '';
  const [nameDraft, setNameDraft] = useState(savedName);
  useEffect(() => setNameDraft(savedName), [savedName]);
  const commitName = () => {
    const next = nameDraft.trim();
    if (!next) {
      setNameDraft(savedName);
    } else if (next !== savedName) {
      onUpdateSetting('device_name', next);
    }
  };

  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);
  const clearHistory = async () => {
    setClearing(true);
    try {
      await onClearHistory();
    } finally {
      setClearing(false);
      setConfirmClear(false);
    }
  };

  const launchAtStartup = settings['start_with_windows'] === '1';
  const showNotifications = settings['show_notifications'] !== '0';

  return (
    <div className="fade-in settinggrid">
      <nav className="panel settingsmenu" aria-label="Settings sections">
        <button
          type="button"
          className={`settings-tab ${tab === 'general' ? 'active' : ''}`}
          aria-current={tab === 'general' ? 'page' : undefined}
          onClick={() => setTab('general')}
        >
          <SlidersHorizontal size={18} strokeWidth={1.9} aria-hidden="true" />
          <span>General</span>
        </button>
        <button
          type="button"
          className={`settings-tab ${tab === 'network' ? 'active' : ''}`}
          aria-current={tab === 'network' ? 'page' : undefined}
          onClick={() => setTab('network')}
        >
          <Network size={18} strokeWidth={1.9} aria-hidden="true" />
          <span>Network</span>
        </button>
        <button
          type="button"
          className={`settings-tab ${tab === 'devices' ? 'active' : ''}`}
          aria-current={tab === 'devices' ? 'page' : undefined}
          onClick={() => setTab('devices')}
        >
          <Laptop size={18} strokeWidth={1.9} aria-hidden="true" />
          <span>Trusted devices</span>
        </button>
        <button
          type="button"
          className={`settings-tab ${tab === 'storage' ? 'active' : ''}`}
          aria-current={tab === 'storage' ? 'page' : undefined}
          onClick={() => setTab('storage')}
        >
          <HardDrive size={18} strokeWidth={1.9} aria-hidden="true" />
          <span>Storage</span>
        </button>
        <button
          type="button"
          className={`settings-tab ${tab === 'about' ? 'active' : ''}`}
          aria-current={tab === 'about' ? 'page' : undefined}
          onClick={() => setTab('about')}
        >
          <Info size={18} strokeWidth={1.9} aria-hidden="true" />
          <span>About</span>
        </button>
      </nav>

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
                value={nameDraft}
                maxLength={64}
                onChange={(e) => setNameDraft(e.target.value)}
                onBlur={commitName}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') e.currentTarget.blur();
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
                <small>{themeMode === 'classic' ? 'Original light/dark appearance' : 'Select to return to original light/dark'}</small>
              </div>
              <AppearanceDropdown value={appearance} onChange={onChangeAppearance} paletteActive={themeMode === 'palette'} />
            </div>
            <div className="settingrow accent-setting">
              <div>
                <strong>App colors</strong>
                <small>{themeMode === 'palette' ? 'Custom color theme active' : 'Select a color to switch to the custom theme'}</small>
              </div>
              <div className="palette-picker" role="group" aria-label="App color themes">
                {[
                  { value: 'blue', label: 'Blue', main: '#1717b8', accent: '#ff343d', accentName: 'coral' },
                  { value: 'violet', label: 'Violet', main: '#7040d5', accent: '#f2b832', accentName: 'gold' },
                  { value: 'teal', label: 'Teal', main: '#087e78', accent: '#ef8850', accentName: 'orange' },
                  { value: 'amber', label: 'Amber', main: '#a85800', accent: '#276be8', accentName: 'blue' },
                ].map((palette) => (
                  <button
                    key={palette.value}
                    type="button"
                    className="palette-choice"
                    aria-label={`${palette.label} theme with ${palette.accentName} accent`}
                    aria-pressed={themeMode === 'palette' && colorTheme === palette.value}
                    title={`${palette.label} theme`}
                    onClick={() => onChangeColorTheme(palette.value as ColorTheme)}
                  >
                    <span className="palette-swatch" aria-hidden="true">
                      <span className="palette-main" style={{ backgroundColor: palette.main }} />
                      <span className="palette-accent" style={{ backgroundColor: palette.accent }} />
                    </span>
                    <span>{palette.label}</span>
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

            <div className="heading" style={{ marginTop: 'var(--space-6, 24px)' }}>
              History &amp; privacy
            </div>
            <div className="settingrow">
              <div>
                <strong>Keep finished transfers</strong>
                <small>Older entries, with their file names, are deleted automatically</small>
              </div>
              <select
                className="setting-input"
                aria-label="Keep finished transfers"
                value={settings['history_retention_days'] || '0'}
                onChange={(e) => onUpdateSetting('history_retention_days', e.target.value)}
              >
                <option value="0">Forever</option>
                <option value="90">90 days</option>
                <option value="30">30 days</option>
                <option value="7">7 days</option>
                <option value="1">1 day</option>
              </select>
            </div>
            <div className="settingrow">
              <div>
                <strong>Clear transfer history</strong>
                <small>
                  Removes finished transfers and their file names from this app. Received files and
                  running or paused transfers are not touched.
                </small>
              </div>
              {confirmClear ? (
                <div style={{ display: 'flex', gap: 8, flexShrink: 0 }}>
                  <button type="button" className="secondary" disabled={clearing} onClick={() => setConfirmClear(false)} style={{ whiteSpace: "nowrap" }}>
                    Cancel
                  </button>
                  <button type="button" className="primary" disabled={clearing} onClick={() => void clearHistory()} style={{ whiteSpace: "nowrap" }}>
                    {clearing ? 'Clearing…' : 'Clear now'}
                  </button>
                </div>
              ) : (
                <button type="button" className="secondary" onClick={() => setConfirmClear(true)}>
                  Clear history
                </button>
              )}
            </div>
          </div>
        )}

        {tab === 'about' && (
          <div>
            <div className="heading">About EtherShare</div>
            <div className="muted">Simple, direct peer-to-peer file transfers over Ethernet.</div>
            <div className="settingrow">
              <strong>Application version</strong>
              <span style={{ fontSize: 'var(--text-sm)' }}>1.0.1 (LFTP v1)</span>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
