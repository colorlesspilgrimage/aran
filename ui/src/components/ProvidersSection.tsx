import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { ProviderRow } from '../api';
import { formatDate, providerKindLabel } from '../format';
import Badge from './Badge';

interface ProvidersSectionProps {
  orgId: string;
}

const PROVIDER_KINDS = ['openai', 'anthropic', 'openai_compat', 'codex_oauth', 'claude_oauth'];

function isOAuthKind(kind: string): boolean {
  return kind === 'codex_oauth' || kind === 'claude_oauth';
}

export default function ProvidersSection({ orgId }: ProvidersSectionProps) {
  const [providers, setProviders] = useState<ProviderRow[]>([]);
  const [notice, setNotice] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<string | null>(null);
  const [name, setName] = useState('');
  const [kind, setKind] = useState('openai');
  const [baseUrl, setBaseUrl] = useState('');
  const [model, setModel] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [enabled, setEnabled] = useState(false);
  const [tosAck, setTosAck] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [rowBusy, setRowBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    Promise.all([api.listProviders(orgId), api.getProviderNotice(orgId)])
      .then(([listRes, noticeRes]) => {
        if (cancelled) return;
        setProviders(listRes.providers ?? []);
        setNotice(noticeRes.subscription_oauth_warning ?? '');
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

  function resetForm() {
    setName('');
    setKind('openai');
    setBaseUrl('');
    setModel('');
    setApiKey('');
    setEnabled(false);
    setTosAck(false);
    setErrors({});
  }

  function startAdd() {
    resetForm();
    setEditing(null);
    setError(null);
    setStatus(null);
    setFormOpen(true);
  }

  function startEdit(p: ProviderRow) {
    setName(p.provider);
    setKind(p.kind || 'openai');
    setBaseUrl(p.base_url || '');
    setModel(p.model || '');
    setApiKey('');
    setEnabled(Boolean(p.enabled));
    setTosAck((p.tos_ack_version ?? 0) > 0);
    setErrors({});
    setEditing(p.provider);
    setError(null);
    setStatus(null);
    setFormOpen(true);
  }

  function clearError(key: string) {
    setErrors((prev) => (prev[key] ? { ...prev, [key]: '' } : prev));
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    const trimmedName = name.trim();
    if (!trimmedName) {
      next['prov-name'] = 'Enter a provider name.';
    }
    if (isOAuthKind(kind) && !tosAck) {
      next['prov-tos'] = 'Accept the provider terms to use this kind.';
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
      const res = await api.saveProvider(orgId, trimmedName, {
        kind,
        base_url: baseUrl.trim(),
        model: model.trim(),
        ...(apiKey.trim() ? { api_key: apiKey.trim() } : {}),
        enabled,
        tos_ack: tosAck,
      });
      const saved = res.provider;
      setProviders((prev) => {
        const rest = prev.filter((p) => p.provider !== saved.provider);
        return [...rest, saved].sort((a, b) => a.provider.localeCompare(b.provider));
      });
      setApiKey('');
      setFormOpen(false);
      setEditing(null);
      setStatus(`Provider ${saved.provider || trimmedName} saved.`);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleTest(p: ProviderRow) {
    setRowBusy(p.provider);
    setError(null);
    setStatus(null);
    try {
      const res = await api.testProvider(orgId, p.provider);
      if (res.ready) {
        setStatus(`Provider ${p.provider} is ready.`);
      } else {
        setError(`Provider ${p.provider} is not ready${res.error ? `: ${res.error}` : '.'}`);
      }
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setRowBusy(null);
    }
  }

  async function handleDelete(p: ProviderRow) {
    setRowBusy(p.provider);
    setError(null);
    setStatus(null);
    try {
      await api.deleteProvider(orgId, p.provider);
      setProviders((prev) => prev.filter((item) => item.provider !== p.provider));
      if (editing === p.provider) {
        setFormOpen(false);
        setEditing(null);
      }
      setStatus(`Provider ${p.provider} removed.`);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setRowBusy(null);
    }
  }

  const editingRow = editing ? providers.find((p) => p.provider === editing) : undefined;
  const oauth = isOAuthKind(kind);

  return (
    <section className="panel panel-pad settings-section" aria-labelledby="providers-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="providers-heading">
          AI providers
        </h2>
        {!loading && !loadError && !formOpen && (
          <button type="button" className="btn btn-secondary" onClick={startAdd}>
            Add provider
          </button>
        )}
      </div>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading providers…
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

          {providers.length === 0 ? (
            <p className="empty-inline">
              No AI providers yet. Add one so the agent can classify replies, draft messages, and
              negotiate.
            </p>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>Provider</th>
                    <th>Kind</th>
                    <th>Model</th>
                    <th>Enabled</th>
                    <th>Secret</th>
                    <th>Actions</th>
                  </tr>
                </thead>
                <tbody>
                  {providers.map((p) => (
                    <tr key={p.provider}>
                      <td>
                        {p.provider}
                        {p.updated_at && (
                          <span className="cell-sub">Updated {formatDate(p.updated_at)}</span>
                        )}
                      </td>
                      <td>{providerKindLabel(p.kind)}</td>
                      <td>
                        {p.model || <span className="muted">Default</span>}
                        {p.base_url && <span className="cell-sub">{p.base_url}</span>}
                      </td>
                      <td>
                        <Badge tone={p.enabled ? 'good' : 'neutral'}>
                          {p.enabled ? 'Enabled' : 'Disabled'}
                        </Badge>
                      </td>
                      <td>
                        <Badge tone={p.has_secret ? 'good' : 'neutral'}>
                          {p.has_secret ? 'Saved' : 'None'}
                        </Badge>
                      </td>
                      <td>
                        <div className="row-actions">
                          <button
                            type="button"
                            className="btn btn-secondary btn-small"
                            onClick={() => startEdit(p)}
                            disabled={rowBusy !== null}
                          >
                            Edit
                          </button>
                          <button
                            type="button"
                            className="btn btn-secondary btn-small"
                            onClick={() => handleTest(p)}
                            disabled={rowBusy !== null}
                          >
                            {rowBusy === p.provider ? 'Testing…' : 'Test'}
                          </button>
                          <button
                            type="button"
                            className="btn btn-quiet btn-small"
                            onClick={() => handleDelete(p)}
                            disabled={rowBusy !== null}
                          >
                            Delete
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          {formOpen && (
            <form className="inline-form" onSubmit={handleSave} noValidate>
              <h3 className="sub-heading">
                {editing ? `Edit ${editing}` : 'Add a provider'}
              </h3>
              <div className="field-row">
                <div className="field">
                  <label htmlFor="prov-name">Provider name</label>
                  <input
                    id="prov-name"
                    type="text"
                    value={name}
                    readOnly={editing !== null}
                    onChange={(e) => {
                      setName(e.target.value);
                      clearError('prov-name');
                    }}
                    disabled={busy}
                    aria-invalid={errors['prov-name'] ? true : undefined}
                    aria-describedby={
                      errors['prov-name'] ? 'prov-name-hint prov-name-error' : 'prov-name-hint'
                    }
                    required
                  />
                  {errors['prov-name'] && (
                    <p className="field-error" id="prov-name-error" aria-live="polite">
                      {errors['prov-name']}
                    </p>
                  )}
                  <p className="hint" id="prov-name-hint">
                    A label for this organization, for example anthropic-main.
                  </p>
                </div>
                <div className="field">
                  <label htmlFor="prov-kind">Kind</label>
                  <select
                    id="prov-kind"
                    value={kind}
                    onChange={(e) => {
                      setKind(e.target.value);
                      clearError('prov-tos');
                    }}
                    disabled={busy}
                  >
                    {PROVIDER_KINDS.map((k) => (
                      <option key={k} value={k}>
                        {providerKindLabel(k)}
                      </option>
                    ))}
                  </select>
                </div>
              </div>

              <div className="field-row">
                <div className="field">
                  <label htmlFor="prov-base-url">Base URL</label>
                  <input
                    id="prov-base-url"
                    type="text"
                    value={baseUrl}
                    onChange={(e) => setBaseUrl(e.target.value)}
                    disabled={busy}
                    aria-describedby="prov-base-url-hint"
                  />
                  <p className="hint" id="prov-base-url-hint">
                    Optional. Leave blank to use the provider default.
                  </p>
                </div>
                <div className="field">
                  <label htmlFor="prov-model">Model</label>
                  <input
                    id="prov-model"
                    type="text"
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                    disabled={busy}
                    aria-describedby="prov-model-hint"
                  />
                  <p className="hint" id="prov-model-hint">
                    Optional. Leave blank to use the provider default.
                  </p>
                </div>
              </div>

              <div className="field">
                <label htmlFor="prov-key">API key</label>
                <input
                  id="prov-key"
                  type="password"
                  autoComplete="off"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  disabled={busy}
                  aria-describedby="prov-key-hint"
                />
                <p className="hint" id="prov-key-hint">
                  {editingRow?.has_secret
                    ? 'A key is saved. Leave blank to keep it. Saved keys are never shown again.'
                    : 'Stored encrypted. The key is never shown again after saving.'}
                </p>
              </div>

              <div className="field-check">
                <input
                  id="prov-enabled"
                  type="checkbox"
                  checked={enabled}
                  onChange={(e) => setEnabled(e.target.checked)}
                  disabled={busy}
                />
                <div>
                  <label htmlFor="prov-enabled">Enabled</label>
                  <p className="hint">Let the agent use this provider for its tasks.</p>
                </div>
              </div>

              {oauth && (
                <>
                  <div className="notice">
                    <Badge tone="attention">Terms required</Badge>
                    <p>
                      {notice ||
                        'This provider uses a subscription sign-in. Check the provider terms before connecting it.'}
                    </p>
                  </div>
                  <div className="field-check">
                    <input
                      id="prov-tos"
                      type="checkbox"
                      checked={tosAck}
                      onChange={(e) => {
                        setTosAck(e.target.checked);
                        clearError('prov-tos');
                      }}
                      disabled={busy}
                      aria-invalid={errors['prov-tos'] ? true : undefined}
                      aria-describedby={errors['prov-tos'] ? 'prov-tos-error' : undefined}
                    />
                    <div>
                      <label htmlFor="prov-tos">I accept the provider terms</label>
                      <p className="hint">Required for subscription sign-in providers.</p>
                    </div>
                  </div>
                  {errors['prov-tos'] && (
                    <p className="field-error" id="prov-tos-error" aria-live="polite">
                      {errors['prov-tos']}
                    </p>
                  )}
                </>
              )}

              <div className="inline-actions">
                <button type="submit" className="btn btn-primary" disabled={busy}>
                  {busy ? 'Saving…' : 'Save provider'}
                </button>
                <button
                  type="button"
                  className="btn btn-quiet"
                  onClick={() => {
                    setFormOpen(false);
                    setEditing(null);
                    setErrors({});
                    setApiKey('');
                    setError(null);
                  }}
                  disabled={busy}
                >
                  Cancel
                </button>
              </div>
            </form>
          )}
        </>
      )}
    </section>
  );
}
