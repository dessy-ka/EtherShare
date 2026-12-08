import React, { useState } from 'react';
import type { PeerEndpoint } from '../types/ethershare';
import { bridge } from '../services/wailsBridge';

interface PairingDialogProps {
  peer: PeerEndpoint | null;
  onClose: () => void;
  onPaired: (peerName: string) => void;
}

export const PairingDialog: React.FC<PairingDialogProps> = ({ peer, onClose, onPaired }) => {
  const [mode, setMode] = useState<'enter' | 'show'>('enter');
  const [codeInput, setCodeInput] = useState('');
  const [generatedCode, setGeneratedCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  if (!peer) return null;

  const handleGenerate = async () => {
    setError('');
    setBusy(true);
    try {
      const res = await bridge.generatePairingCode();
      setGeneratedCode(res.code);
      setMode('show');
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  };

  const handleSubmitCode = async (e: React.FormEvent) => {
    e.preventDefault();
    if (codeInput.trim().length !== 8) {
      setError('Enter the 8-digit pairing code shown on the other computer.');
      return;
    }
    setError('');
    setBusy(true);
    try {
      const res = await bridge.initiatePairing(peer.device_id, codeInput.trim());
      if (res.success) {
        onPaired(res.peer_name || peer.device_name);
        onClose();
      }
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div className="completion-modal" onClick={(e) => e.stopPropagation()}>
        <h2>Pair with {peer.device_name}</h2>
        <p>
          Verify this device using a short-lived 8-digit SPAKE2+ pairing code. Codes expire after 2 minutes.
        </p>

        <div style={{ display: 'flex', gap: 8, justifyContent: 'center', marginBottom: 16 }}>
          <button
            type="button"
            className={mode === 'enter' ? 'primary' : 'secondary'}
            onClick={() => setMode('enter')}
          >
            Enter Code
          </button>
          <button
            type="button"
            className={mode === 'show' ? 'primary' : 'secondary'}
            onClick={handleGenerate}
            disabled={busy}
          >
            Generate Code
          </button>
        </div>

        {mode === 'enter' ? (
          <form onSubmit={handleSubmitCode}>
            <input
              type="text"
              inputMode="numeric"
              maxLength={8}
              placeholder="8-digit code"
              value={codeInput}
              onChange={(e) => setCodeInput(e.target.value.replace(/\D/g, ''))}
              style={{
                width: '100%',
                padding: '10px 12px',
                borderRadius: 8,
                border: '1px solid var(--border-panel)',
                background: 'var(--bg-input)',
                color: 'var(--text-primary)',
                textAlign: 'center',
                fontSize: 'var(--text-lg)',
                letterSpacing: 4,
                fontWeight: 700,
              }}
            />
            {error && <div style={{ color: '#c65b43', fontSize: 'var(--text-sm)', marginTop: 8 }}>{error}</div>}
            <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end', marginTop: 16 }}>
              <button type="button" className="secondary" onClick={onClose}>
                Cancel
              </button>
              <button type="submit" className="primary" disabled={busy}>
                {busy ? 'Pairing…' : 'Pair Device'}
              </button>
            </div>
          </form>
        ) : (
          <div>
            <div
              style={{
                padding: '14px',
                borderRadius: 10,
                background: 'var(--accent-soft)',
                color: 'var(--accent-text)',
                fontSize: 'var(--text-xl)',
                fontWeight: 800,
                letterSpacing: 5,
              }}
            >
              {generatedCode || '••••••••'}
            </div>
            <p style={{ marginTop: 10 }}>Enter this code on {peer.device_name} to complete pairing.</p>
            <button type="button" className="secondary" onClick={onClose}>
              Close
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
