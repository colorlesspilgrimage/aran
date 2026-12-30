import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { MailConfig } from '../api';
import { mailKindLabel } from '../format';
import Badge from './Badge';

interface MailboxSectionProps {
  orgId: string;
}

const MAIL_KINDS = ['gmail', 'graph', 'smtp'];

function metaToText(meta: unknown): string {
  if (meta === undefined || meta === null) return '{}';
  try {
    return JSON.stringify(meta, null, 2);
  } catch {
    return '{}';
  }
}

export default function MailboxSection({ orgId }: MailboxSectionProps) {
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [configured, setConfigured] = useState(false);
  const [hasSecret, setHasSecret] = useState(false);
  const [kind, setKind] = useState('smtp');
  const [address, setAddress] = useState('');
  const [secret, setSecret] = useState('');
  const [metaText, setMetaText] = useState('{}');
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [testBusy, setTestBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  function applyMail(mail: MailConfig | null) {
    setConfigured(mail !== null);
    setKind(mail?.kind || 'smtp');
    setAddress(mail?.address || '');
    setMetaText(metaToText(mail?.meta));
    setHasSecret(Boolean(mail?.has_secret));
    setSecret('');
  }

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    api
      .getMail(orgId)
      .then((res) => {
        if (cancelled) return;
        applyMail(res.mail ?? null);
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

  function clearError(key: string) {
    setErrors((prev) => (prev[key] ? { ...prev, [key]: '' } : prev));
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    if (!address.trim()) {
      next['mail-address'] = 'Enter the mailbox address.';
    }
    if (!secret.trim() && !hasSecret) {
      next['mail-secret'] = 'Enter the mailbox secret.';
    }
    let parsedMeta: unknown;
    if (metaText.trim()) {
      try {
        parsedMeta = JSON.parse(metaText);
        if (!parsedMeta || typeof parsedMeta !== 'object' || Array.isArray(parsedMeta)) {
          next['mail-meta'] = 'Enter a JSON object for metadata.';
        }
      } catch {
        next['mail-meta'] = 'Enter valid JSON for metadata.';
      }
    }
    setErrors(next);
    const first = Object.keys(next)[0];
    if (first) {
      document.getElementById(first)?.focus();
      return;
    }
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.saveMail(orgId, {
        kind,
        address: address.trim(),
        ...(secret.trim() ? { secret: secret.trim() } : {}),
        ...(parsedMeta !== undefined ? { meta: parsedMeta } : {}),
      });
      const saved = res.mail ?? {
        kind,
        address: address.trim(),
        meta: parsedMeta,
        has_secret: hasSecret || Boolean(secret.trim()),
      };
      setConfigured(true);
      setKind(saved.kind || kind);
      setAddress(saved.address || address.trim());
      setMetaText(metaToText(saved.meta ?? parsedMeta));
      setHasSecret(Boolean(saved.has_secret ?? (hasSecret || Boolean(secret.trim()))));
      setSecret('');
      setStatus('Mailbox saved.');
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleTest() {
    setTestBusy(true);
    setError(null);
    setStatus(null);
    try {
      const res = await api.testMail(orgId);
      if (res.ok) {
        setStatus('Mailbox test passed.');
      } else {
        setError(`Mailbox test failed${res.error ? `: ${res.error}` : '.'}`);
      }
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setTestBusy(false);
    }
  }

  async function handleDelete() {
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      await api.deleteMail(orgId);
      applyMail(null);
      setStatus('Mailbox removed.');
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel panel-pad settings-section" aria-labelledby="mailbox-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="mailbox-heading">
          Mailbox
        </h2>
        {!loading && !loadError && (
          <Badge tone={configured ? (hasSecret ? 'good' : 'attention') : 'neutral'}>
            {configured ? (hasSecret ? 'Secret saved' : 'No secret') : 'Not set'}
          </Badge>
        )}
      </div>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading mailbox…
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
          {error && (
            <div className="alert" role="alert">
              <p>{error}</p>
            </div>
          )}
          {status && (
            <p className="form-status" role="status">
              {status}
            </p>
          )}

          <form className="settings-form" onSubmit={handleSave} noValidate>
            <p className="hint panel-hint">
              Outbound reminders and replies are sent through this mailbox. Inbound replies are read
              from it.
            </p>
            <div className="field-row">
              <div className="field">
                <label htmlFor="mail-kind">Kind</label>
                <select
                  id="mail-kind"
                  value={kind}
                  onChange={(e) => {
                    setKind(e.target.value);
                    clearError('mail-secret');
                  }}
                  disabled={busy}
                >
                  {MAIL_KINDS.map((k) => (
                    <option key={k} value={k}>
                      {mailKindLabel(k)}
                    </option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label htmlFor="mail-address">Address</label>
                <input
                  id="mail-address"
                  type="email"
                  value={address}
                  onChange={(e) => {
                    setAddress(e.target.value);
                    clearError('mail-address');
                  }}
                  disabled={busy}
                  aria-invalid={errors['mail-address'] ? true : undefined}
                  aria-describedby={
                    errors['mail-address']
                      ? 'mail-address-hint mail-address-error'
                      : 'mail-address-hint'
                  }
                  required
                />
                {errors['mail-address'] && (
                  <p className="field-error" id="mail-address-error" aria-live="polite">
                    {errors['mail-address']}
                  </p>
                )}
                <p className="hint" id="mail-address-hint">
                  The address debtors see in the From line.
                </p>
              </div>
            </div>

            <div className="field">
              <label htmlFor="mail-secret">Secret</label>
              <input
                id="mail-secret"
                type="password"
                autoComplete="off"
                value={secret}
                onChange={(e) => {
                  setSecret(e.target.value);
                  clearError('mail-secret');
                }}
                disabled={busy}
                aria-invalid={errors['mail-secret'] ? true : undefined}
                aria-describedby={
                  errors['mail-secret']
                    ? 'mail-secret-hint mail-secret-error'
                    : 'mail-secret-hint'
                }
              />
              {errors['mail-secret'] && (
                <p className="field-error" id="mail-secret-error" aria-live="polite">
                  {errors['mail-secret']}
                </p>
              )}
              <p className="hint" id="mail-secret-hint">
                {hasSecret
                  ? 'A secret is saved. Leave blank to keep it. Saved secrets are never shown again.'
                  : 'Stored encrypted. The secret is never shown again after saving.'}
              </p>
            </div>

            <div className="field">
              <label htmlFor="mail-meta">Metadata (JSON)</label>
              <textarea
                id="mail-meta"
                className="code-area"
                rows={5}
                value={metaText}
                onChange={(e) => {
                  setMetaText(e.target.value);
                  clearError('mail-meta');
                }}
                disabled={busy}
                aria-invalid={errors['mail-meta'] ? true : undefined}
                aria-describedby={
                  errors['mail-meta'] ? 'mail-meta-hint mail-meta-error' : 'mail-meta-hint'
                }
              />
              {errors['mail-meta'] && (
                <p className="field-error" id="mail-meta-error" aria-live="polite">
                  {errors['mail-meta']}
                </p>
              )}
              <p className="hint" id="mail-meta-hint">
                Optional. Provider settings such as an SMTP host and port, as a JSON object.
              </p>
            </div>

            <div className="form-actions">
              <button type="submit" className="btn btn-primary" disabled={busy}>
                {busy ? 'Saving…' : 'Save mailbox'}
              </button>
              <button
                type="button"
                className="btn btn-secondary"
                onClick={handleTest}
                disabled={busy || testBusy}
              >
                {testBusy ? 'Testing…' : 'Test mailbox'}
              </button>
              {configured && (
                <button
                  type="button"
                  className="btn btn-quiet"
                  onClick={handleDelete}
                  disabled={busy || testBusy}
                >
                  Remove mailbox
                </button>
              )}
            </div>
          </form>
        </>
      )}
    </section>
  );
}
