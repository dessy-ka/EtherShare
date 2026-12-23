import React, { useCallback, useEffect, useRef, useState } from 'react';
import type { PeerEndpoint } from '../types/ethershare';
import { bridge } from '../services/wailsBridge';

export interface PairingSession {
  peer: PeerEndpoint;
  mode: 'show' | 'enter';
  code?: string;
  expiresAt?: string;
}

interface PairingDialogProps {
  session: PairingSession | null;
  onClose: () => void;
  onRegenerate: (peer: PeerEndpoint) => Promise<void>;
  onPaired: (peerName: string) => void;
}

const DIGIT_COUNT = 8;
// After this many codes in a row that nobody entered, stop asking the other
// computer to open its dialog again and let the user choose to continue.
const MAX_AUTO_REGENERATIONS = 3;

function secondsRemaining(expiresAt?: string): number {
  if (!expiresAt) return 0;
  const target = Date.parse(expiresAt);
  if (Number.isNaN(target)) return 0;
  return Math.max(0, Math.ceil((target - Date.now()) / 1000));
}

function formatTimer(secs: number): string {
  const m = Math.floor(secs / 60);
  const s = secs % 60;
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

export const PairingDialog: React.FC<PairingDialogProps> = ({
  session,
  onClose,
  onRegenerate,
  onPaired,
}) => {
  const [digits, setDigits] = useState<string[]>(() => Array(DIGIT_COUNT).fill(''));
  const [status, setStatus] = useState<'idle' | 'verifying' | 'success' | 'error'>('idle');
  const [error, setError] = useState('');
  const [shakeKey, setShakeKey] = useState(0);
  const [remaining, setRemaining] = useState(() => secondsRemaining(session?.expiresAt));
  const [regenerating, setRegenerating] = useState(false);
  const [stalled, setStalled] = useState(false);

  const inputRefs = useRef<Array<HTMLInputElement | null>>([]);
  const regenTriggeredForRef = useRef<string | undefined>(undefined);
  const successTimerRef = useRef<number | null>(null);
  const regenCountRef = useRef(0);
  const statusRef = useRef(status);
  statusRef.current = status;

  useEffect(() => {
    setRemaining(secondsRemaining(session?.expiresAt));
    regenTriggeredForRef.current = undefined;
    setStalled(false);
    // The other computer sent a fresh invite (its code changed): whatever was typed is stale.
    if (session?.mode === 'enter' && statusRef.current !== 'verifying' && statusRef.current !== 'success') {
      setDigits(Array(DIGIT_COUNT).fill(''));
      setStatus('idle');
      setError('');
      window.setTimeout(() => inputRefs.current[0]?.focus(), 30);
    }
  }, [session?.expiresAt, session?.code, session?.mode]);

  useEffect(() => {
    if (session?.mode === 'enter') {
      window.setTimeout(() => {
        inputRefs.current[0]?.focus();
      }, 30);
    }
    return () => {
      if (successTimerRef.current !== null) {
        window.clearTimeout(successTimerRef.current);
      }
    };
  }, [session?.mode, session?.peer.device_id]);

  // Countdown timer + automatic regeneration on expiry for the code-displaying host.
  useEffect(() => {
    if (!session || !session.expiresAt || status === 'success') return;
    const tick = () => {
      const secs = secondsRemaining(session.expiresAt);
      setRemaining(secs);
      if (
        secs === 0 &&
        session.mode === 'show' &&
        !regenerating &&
        regenTriggeredForRef.current !== session.expiresAt
      ) {
        regenTriggeredForRef.current = session.expiresAt;
        if (regenCountRef.current >= MAX_AUTO_REGENERATIONS) {
          setStalled(true);
          return;
        }
        regenCountRef.current += 1;
        setRegenerating(true);
        void onRegenerate(session.peer).finally(() => setRegenerating(false));
      }
    };
    tick();
    const id = window.setInterval(tick, 500);
    return () => window.clearInterval(id);
  }, [session, status, regenerating, onRegenerate]);

  const submitCode = useCallback(
    async (fullCode: string) => {
      if (!session || fullCode.length !== DIGIT_COUNT || status === 'verifying' || status === 'success') {
        return;
      }
      setStatus('verifying');
      setError('');
      try {
        const res = await bridge.initiatePairing(session.peer.device_id, fullCode);
        if (res.success) {
          setStatus('success');
          successTimerRef.current = window.setTimeout(() => {
            onPaired(res.peer_name || session.peer.device_name);
            onClose();
          }, 550);
          return;
        }
        throw new Error('Wrong code');
      } catch (err) {
        const raw = String(err || '').toLowerCase();
        if (raw.includes('too many') || raw.includes('expired')) {
          setError(String(err).replace(/^Error:\s*/i, ''));
        } else {
          setError('Wrong code. Please try again.');
        }
        setStatus('error');
        setShakeKey((k) => k + 1);
      }
    },
    [session, status, onPaired, onClose]
  );

  if (!session) return null;

  const { peer, mode, code } = session;

  const updateDigit = (index: number, rawValue: string) => {
    if (status === 'verifying' || status === 'success') return;
    const onlyDigits = rawValue.replace(/\D/g, '');
    if (!onlyDigits) {
      const next = [...digits];
      next[index] = '';
      setDigits(next);
      if (status === 'error') {
        setStatus('idle');
        setError('');
      }
      return;
    }

    const next = [...digits];
    let cursor = index;
    for (const ch of onlyDigits) {
      if (cursor >= DIGIT_COUNT) break;
      next[cursor] = ch;
      cursor++;
    }
    setDigits(next);
    if (status === 'error') {
      setStatus('idle');
      setError('');
    }

    if (cursor < DIGIT_COUNT) {
      inputRefs.current[cursor]?.focus();
    } else {
      inputRefs.current[DIGIT_COUNT - 1]?.blur();
      const joined = next.join('');
      if (joined.length === DIGIT_COUNT) {
        void submitCode(joined);
      }
    }
  };

  const handleKeyDown = (index: number, e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Backspace') {
      if (digits[index]) {
        const next = [...digits];
        next[index] = '';
        setDigits(next);
        if (status === 'error') {
          setStatus('idle');
          setError('');
        }
      } else if (index > 0) {
        e.preventDefault();
        const next = [...digits];
        next[index - 1] = '';
        setDigits(next);
        if (status === 'error') {
          setStatus('idle');
          setError('');
        }
        inputRefs.current[index - 1]?.focus();
      }
    } else if (e.key === 'ArrowLeft' && index > 0) {
      e.preventDefault();
      inputRefs.current[index - 1]?.focus();
    } else if (e.key === 'ArrowRight' && index < DIGIT_COUNT - 1) {
      e.preventDefault();
      inputRefs.current[index + 1]?.focus();
    } else if (e.key === 'Enter') {
      const joined = digits.join('');
      if (joined.length === DIGIT_COUNT) {
        void submitCode(joined);
      }
    }
  };

  const handlePaste = (e: React.ClipboardEvent<HTMLInputElement>) => {
    e.preventDefault();
    const pasted = e.clipboardData.getData('text').replace(/\D/g, '').slice(0, DIGIT_COUNT);
    if (!pasted) return;
    const next = Array(DIGIT_COUNT).fill('');
    for (let i = 0; i < pasted.length; i++) {
      next[i] = pasted[i];
    }
    setDigits(next);
    if (status === 'error') {
      setStatus('idle');
      setError('');
    }
    if (pasted.length === DIGIT_COUNT) {
      inputRefs.current[DIGIT_COUNT - 1]?.blur();
      void submitCode(pasted);
    } else {
      inputRefs.current[pasted.length]?.focus();
    }
  };

  const handleCancel = () => {
    // Dismissing the entry dialog tells the backend to answer this computer's
    // further invites with "declined" for a while, so the dialog doesn't pop straight back.
    if (mode === 'enter' && status !== 'success') {
      void bridge.declinePairing(peer.device_id).catch(() => undefined);
    }
    onClose();
  };

  const handleNewCode = () => {
    regenCountRef.current = 1;
    regenTriggeredForRef.current = session.expiresAt;
    setStalled(false);
    setRegenerating(true);
    void onRegenerate(peer).finally(() => setRegenerating(false));
  };

  const name = <span className="pairing-name">{peer.device_name}</span>;

  const formattedCode = code && code.length === 8 ? `${code.slice(0, 4)} — ${code.slice(4)}` : '•••• — ••••';

  return (
    <div className="modal-backdrop" onClick={handleCancel}>
      <div className="completion-modal pairing-modal" onClick={(e) => e.stopPropagation()}>
        <h2>Pair with {name}</h2>

        {mode === 'show' ? (
          <div>
            <p>Enter this 8-digit code on {name} to complete pairing.</p>
            <div className="pairing-code-display" aria-label="Pairing code">
              {formattedCode}
            </div>
            <div className={`pairing-timer ${remaining <= 15 ? 'expiring' : ''}`}>
              {regenerating
                ? 'Generating a new code…'
                : stalled
                  ? 'Code expired'
                  : `New code in ${formatTimer(remaining)}`}
            </div>
            <div style={{ display: 'flex', justifyContent: 'center', gap: 10, marginTop: 18 }}>
              {stalled && !regenerating && (
                <button type="button" className="primary" onClick={handleNewCode}>
                  Get a new code
                </button>
              )}
              <button type="button" className="secondary" onClick={handleCancel}>
                Cancel
              </button>
            </div>
          </div>
        ) : (
          <div>
            <p>Enter the 8-digit pairing code shown on {name}.</p>

            <div
              key={shakeKey}
              className={`otp-grid ${status === 'error' ? 'otp-shake' : ''}`}
              role="group"
              aria-label="8-digit pairing code"
            >
              {digits.map((digit, i) => (
                <React.Fragment key={i}>
                  {i === 4 && <span className="otp-sep" aria-hidden="true">–</span>}
                  <input
                    ref={(el) => {
                      inputRefs.current[i] = el;
                    }}
                    type="text"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    maxLength={DIGIT_COUNT}
                    aria-label={`Digit ${i + 1} of ${DIGIT_COUNT}`}
                    className={`otp-box ${
                      status === 'success' ? 'success' : status === 'error' ? 'error' : ''
                    }`}
                    value={digit}
                    disabled={status === 'verifying' || status === 'success'}
                    onChange={(e) => updateDigit(i, e.target.value)}
                    onKeyDown={(e) => handleKeyDown(i, e)}
                    onPaste={handlePaste}
                  />
                </React.Fragment>
              ))}
            </div>

            {status === 'error' && error && <div className="pairing-error">{error}</div>}
            {status === 'success' && <div className="pairing-success">Code verified — paired!</div>}
            {status === 'verifying' && <div className="pairing-timer">Checking code…</div>}

            {status !== 'success' && status !== 'verifying' && (
              <div className={`pairing-timer ${remaining <= 15 ? 'expiring' : ''}`}>
                {remaining > 0
                  ? `Expires in ${formatTimer(remaining)}`
                  : 'Code expired — waiting for a new code…'}
              </div>
            )}

            <div style={{ display: 'flex', justifyContent: 'center', marginTop: 18 }}>
              <button type="button" className="secondary" onClick={handleCancel}>
                Cancel
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
