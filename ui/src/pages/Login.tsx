import { useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import LedgerMark from '../components/LedgerMark';

interface LoginProps {
  onLoggedIn: () => void | Promise<void>;
}

export default function Login({ onLoggedIn }: LoginProps) {
  const [email, setEmail] = useState('');
  const [code, setCode] = useState('');
  const [step, setStep] = useState<'email' | 'code'>('email');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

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
  }

  return (
    <main className="auth">
      <section className="auth-brand" aria-label="About aran">
        <div className="auth-brand-top">
          <LedgerMark size={26} />
          <span>aran</span>
        </div>
        <div className="auth-brand-copy">
          <p className="auth-headline">Every invoice, tracked from due date to paid.</p>
          <p>
            See which invoices are overdue, what the debtor promised, and what has been paid.
          </p>
        </div>
      </section>

      <section className="auth-panel" aria-labelledby="signin-heading">
        <div className="auth-form">
          {step === 'email' ? (
            <>
              <h1 id="signin-heading">Sign in</h1>
              <p className="auth-form-sub">
                We&apos;ll email you a one-time code. No password needed.
              </p>
              <p className="auth-form-sub auth-signup-note">
                New to aran? Enter your email above to create an account and your first
                organisation.
              </p>
            </>
          ) : (
            <>
              <h1 id="signin-heading">Enter your code</h1>
              <p className="auth-form-sub">
                If {email.trim()} has an account, we sent it a sign-in code.
              </p>
            </>
          )}

          {error && (
            <div className="alert" role="alert">
              <p>{error}</p>
            </div>
          )}

          {step === 'email' ? (
            <form onSubmit={handleRequestCode} noValidate>
              <div className="field">
                <label htmlFor="signin-email">Email</label>
                <input
                  id="signin-email"
                  type="email"
                  name="email"
                  autoComplete="email"
                  placeholder="you@company.com"
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  disabled={busy}
                  required
                />
              </div>
              <button type="submit" className="btn btn-primary btn-block" disabled={busy}>
                {busy ? 'Sending code…' : 'Send sign-in code'}
              </button>
            </form>
          ) : (
            <form onSubmit={handleVerify} noValidate>
              <div className="field">
                <label htmlFor="signin-code">Sign-in code</label>
                <input
                  id="signin-code"
                  type="text"
                  name="code"
                  inputMode="numeric"
                  autoComplete="one-time-code"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  disabled={busy}
                  required
                />
              </div>
              <button type="submit" className="btn btn-primary btn-block" disabled={busy}>
                {busy ? 'Signing in…' : 'Sign in'}
              </button>
              <div className="auth-alt">
                <button type="button" onClick={handleChangeEmail} disabled={busy}>
                  Use a different email
                </button>
              </div>
            </form>
          )}
        </div>
      </section>
    </main>
  );
}
