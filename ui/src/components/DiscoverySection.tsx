import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import { tregModeLabel } from '../format';

interface DiscoverySectionProps {
  orgId: string;
}

const MODES = ['end_user', 'own_token', 'platform'];

export default function DiscoverySection({ orgId }: DiscoverySectionProps) {
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [mode, setMode] = useState('end_user');
  const [hasSecret, setHasSecret] = useState(false);
  const [token, setToken] = useState('');
  const [tregErrors, setTregErrors] = useState<Record<string, string>>({});
  const [tregBusy, setTregBusy] = useState(false);
  const [tregError, setTregError] = useState<string | null>(null);
  const [tregStatus, setTregStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    api
      .getDiscovery(orgId)
      .then((discRes) => {
        if (cancelled) return;
        setMode(discRes.treg?.mode || 'end_user');
        setHasSecret(Boolean(discRes.treg?.has_secret));
        setToken('');
      })
      .catch((err: unknown) => {
        if (!cancelled) setLoadError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [orgId, reloadKey]);

  async function handleSaveTreg(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    if (mode === 'own_token' && !hasSecret && !token.trim()) {
      next['disc-token'] = 'Enter the treg token for own token mode.';
    }
    setTregErrors(next);
    if (next['disc-token']) {
      document.getElementById('disc-token')?.focus();
      return;
    }
    setTregBusy(true);
    setTregError(null);
    setTregStatus(null);
    try {
      const res = await api.saveDiscovery(orgId, {
        mode,
        ...(token.trim() ? { token: token.trim() } : {}),
      });
      setMode(res.treg?.mode || mode);
      setHasSecret(Boolean(res.treg?.has_secret ?? (hasSecret || Boolean(token.trim()))));
      setToken('');
      setTregStatus('Discovery settings saved.');
    } catch (err) {
      setTregError(errorMessage(err));
    } finally {
      setTregBusy(false);
    }
  }

  return (
    <section className="panel panel-pad settings-section" aria-labelledby="discovery-heading">
      <h2 className="panel-title" id="discovery-heading">
        Discovery
      </h2>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading discovery settings…
          </span>
          <div aria-hidden="true">
            <div className="skeleton skeleton-block" />
          </div>
        </div>
      )}

      {!loading && loadError && (
        <div className="alert" role="alert">
          <p>{loadError}</p>
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => setReloadKey((key) => key + 1)}
          >
            Try again
          </button>
        </div>
      )}

      {!loading && !loadError && (
        <>
          {tregError && (
            <div className="alert" role="alert">
              <p>{tregError}</p>
            </div>
          )}
          {tregStatus && (
            <p className="form-status" role="status">
              {tregStatus}
            </p>
          )}

          <form className="settings-form" onSubmit={handleSaveTreg} noValidate>
            <h3 className="sub-heading">treg lookup</h3>
            <p className="hint panel-hint">
              Used to find an email address or phone number when a case has no working contact.
            </p>
            <div className="field-row">
              <div className="field">
                <label htmlFor="disc-mode">Mode</label>
                <select
                  id="disc-mode"
                  value={mode}
                  onChange={(e) => setMode(e.target.value)}
                  disabled={tregBusy}
                  aria-describedby="disc-mode-hint"
                >
                  {MODES.map((m) => (
                    <option key={m} value={m}>
                      {tregModeLabel(m)}
                    </option>
                  ))}
                </select>
                <p className="hint" id="disc-mode-hint">
                  How lookup calls are billed and authenticated.
                </p>
              </div>
              <div className="field">
                <label htmlFor="disc-token">Token</label>
                <input
                  id="disc-token"
                  type="password"
                  autoComplete="off"
                  value={token}
                  onChange={(e) => {
                    setToken(e.target.value);
                    if (tregErrors['disc-token']) {
                      setTregErrors((p) => ({ ...p, 'disc-token': '' }));
                    }
                  }}
                  disabled={tregBusy}
                  aria-invalid={tregErrors['disc-token'] ? true : undefined}
                  aria-describedby={
                    tregErrors['disc-token']
                      ? 'disc-token-hint disc-token-error'
                      : 'disc-token-hint'
                  }
                />
                {tregErrors['disc-token'] && (
                  <p className="field-error" id="disc-token-error" aria-live="polite">
                    {tregErrors['disc-token']}
                  </p>
                )}
                <p className="hint" id="disc-token-hint">
                  {hasSecret
                    ? 'A token is saved. Leave blank to keep it. Saved tokens are never shown again.'
                    : 'Stored encrypted. The token is never shown again after saving.'}
                </p>
              </div>
            </div>
            <div className="form-actions">
              <button type="submit" className="btn btn-primary" disabled={tregBusy}>
                {tregBusy ? 'Saving…' : 'Save discovery'}
              </button>
            </div>
          </form>
        </>
      )}
    </section>
  );
}
