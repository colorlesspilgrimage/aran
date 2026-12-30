import { useState } from 'react';
import { api, errorMessage } from '../api';

interface AcceptInviteProps {
  token: string;
  onAccepted: (orgId: string) => void;
  onSkip: () => void;
}

export default function AcceptInvite({ token, onAccepted, onSkip }: AcceptInviteProps) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function handleAccept() {
    setBusy(true);
    setError(null);
    try {
      const res = await api.acceptInvite(token);
      onAccepted(res.membership.org_id);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="auth-solo">
      <section className="auth-panel" aria-labelledby="invite-heading">
        <div className="auth-form">
          <h1 id="invite-heading">You have an invitation</h1>
          <p className="auth-form-sub">
            Accept it to join the organization. You can switch between organizations from the
            sidebar afterwards.
          </p>
          {error && (
            <div className="alert" role="alert">
              <p>{error}</p>
            </div>
          )}
          <div className="form-actions">
            <button
              type="button"
              className="btn btn-primary"
              onClick={handleAccept}
              disabled={busy}
            >
              {busy ? 'Accepting…' : 'Accept invite'}
            </button>
            <button type="button" className="btn btn-secondary" onClick={onSkip} disabled={busy}>
              Not now
            </button>
          </div>
        </div>
      </section>
    </main>
  );
}
