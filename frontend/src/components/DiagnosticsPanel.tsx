import React, { useEffect, useState } from 'react';
import type { DiagnosticInfo } from '../types/ethershare';
import { bridge } from '../services/wailsBridge';

export const DiagnosticsPanel: React.FC = () => {
  const [diag, setDiag] = useState<DiagnosticInfo | null>(null);
  const [loading, setLoading] = useState(false);

  const refresh = async () => {
    setLoading(true);
    try {
      const info = await bridge.getDiagnostics();
      setDiag(info);
    } catch {
      // ignore in browser preview mode
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    refresh();
  }, []);

  if (!diag) {
    return <div className="muted">Loading network diagnostics…</div>;
  }

  const sel = diag.network_status.selected_adapter;

  return (
    <div className="diag-box">
      <div className="transferhead">
        <strong style={{ fontSize: 'var(--text-sm)' }}>Network &amp; Firewall Diagnostics</strong>
        <button type="button" className="mini-btn" onClick={refresh} disabled={loading}>
          {loading ? 'Refreshing…' : 'Refresh'}
        </button>
      </div>

      <div className="diag-grid">
        <span className="diag-key">Device ID</span>
        <span className="diag-val">{diag.device_id}</span>

        <span className="diag-key">Selected Adapter</span>
        <span className="diag-val">
          {sel ? `${sel.interface_alias} (${sel.description}) · Score ${sel.confidence_score}` : 'None'}
        </span>

        <span className="diag-key">IPv6 Link-Local</span>
        <span className="diag-val">{sel?.ipv6_link_local || 'Unavailable'}</span>

        <span className="diag-key">IPv4 Link-Local</span>
        <span className="diag-val">{sel?.ipv4_link_local || 'Unavailable'}</span>

        <span className="diag-key">mDNS Discovery</span>
        <span className="diag-val">
          {diag.discovery_status.mdns_active
            ? 'Active (UDP 5353)'
            : `Fallback (${diag.discovery_status.mdns_error || 'Inactive'})`}
        </span>

        <span className="diag-key">UDP Fallback</span>
        <span className="diag-val">
          {diag.discovery_status.udp_fallback_active
            ? 'Active (UDP 45877)'
            : diag.discovery_status.udp_fallback_error || 'Inactive'}
        </span>

        <span className="diag-key">TCP Listener</span>
        <span className="diag-val">{diag.listener_addr || 'Not listening'}</span>

        <span className="diag-key">Firewall Rules</span>
        <span className="diag-val">
          {diag.firewall_rules.map((r) => `${r.proto} ${r.port}: ${r.active ? 'Active' : r.details}`).join(' | ')}
        </span>
      </div>

      {diag.recent_errors && diag.recent_errors.length > 0 && (
        <div style={{ marginTop: 10 }}>
          <div className="diag-key" style={{ marginBottom: 4 }}>Recent Errors</div>
          {diag.recent_errors.map((err, i) => (
            <div key={i} className="diag-val" style={{ color: '#c65b43' }}>
              {err}
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
