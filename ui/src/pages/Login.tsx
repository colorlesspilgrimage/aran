import { useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';

interface LoginProps {
  onLoggedIn: () => void | Promise<void>;
}

export default function Login({ onLoggedIn }: LoginProps) {
  const [email, setEmail] = useState('');
  const [code, setCode] = useState('');
  const [step, setStep] = useState<'email' | 'code'>('email');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  async function handleRequestCode(e: FormEvent) {
    e.preventDefault();
    const trimmed = email.trim();
    if (!trimmed) {
      setError('Enter your email address.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api.requestCode(trimmed);
      setStep('code');
      setNotice(`If ${trimmed} has an account, a sign-in code is on its way.`);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleVerify(e: FormEvent) {
    e.preventDefault();
    const trimmedCode = code.trim();
    if (!trimmedCode) {
      setError('Enter the code from your email.');
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api.verify(email.trim(), trimmedCode);
      await onLoggedIn();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function handleChangeEmail() {
    setStep('email');
    setCode('');
    setError(null);
    setNotice(null);
  }

  return (
    <main className="auth-page">
      <div className="card auth-card">
        <h1>aran</h1>
        <p className="muted">Sign in to your accounts-receivable workspace.</p>

        {notice && <p className="notice">{notice}</p>}
        {error && (
          <p role="alert" className="error">
            {error}
          </p>
        )}

        {step === 'email' ? (
          <form onSubmit={handleRequestCode}>
            <label className="field">
              <span>Email</span>
              <input
                type="email"
                name="email"
                autoComplete="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                disabled={busy}
                required
              />
            </label>
            <div className="actions">
              <button type="submit" className="primary" disabled={busy}>
                {busy ? 'Sending…' : 'Send sign-in code'}
              </button>
            </div>
          </form>
        ) : (
          <form onSubmit={handleVerify}>
            <p className="muted">
              Signing in as <strong>{email.trim()}</strong>
            </p>
            <label className="field">
              <span>Sign-in code</span>
              <input
                type="text"
                name="code"
                inputMode="numeric"
                autoComplete="one-time-code"
                value={code}
                onChange={(e) => setCode(e.target.value)}
                disabled={busy}
                required
              />
            </label>
            <div className="actions">
              <button type="submit" className="primary" disabled={busy}>
                {busy ? 'Verifying…' : 'Sign in'}
              </button>
              <button type="button" className="link" onClick={handleChangeEmail} disabled={busy}>
                Use a different email
              </button>
            </div>
          </form>
        )}
      </div>
    </main>
  );
}
