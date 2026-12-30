import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { DNCEntry } from '../api';
import { dncReasonLabel, dncScopeLabel, formatDate } from '../format';

interface DncSectionProps {
  orgId: string;
}

const SCOPES = ['email', 'phone', 'person', 'domain'];
const REASONS = ['opt_out', 'treg_451', 'human', 'complaint'];

export default function DncSection({ orgId }: DncSectionProps) {
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [entries, setEntries] = useState<DNCEntry[]>([]);
  const [scope, setScope] = useState('email');
  const [valueNorm, setValueNorm] = useState('');
  const [reason, setReason] = useState('opt_out');
  const [dncErrors, setDncErrors] = useState<Record<string, string>>({});
  const [dncBusy, setDncBusy] = useState(false);
  const [dncError, setDncError] = useState<string | null>(null);
  const [dncStatus, setDncStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    api
      .listDnc(orgId)
      .then((res) => {
        if (cancelled) return;
        setEntries(res.entries ?? []);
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

  async function handleAddDnc(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    if (!valueNorm.trim()) {
      next['dnc-value'] = 'Enter the value to block.';
    }
    setDncErrors(next);
    if (next['dnc-value']) {
      document.getElementById('dnc-value')?.focus();
      return;
    }
    setDncBusy(true);
    setDncError(null);
    setDncStatus(null);
    try {
      const res = await api.addDnc(orgId, {
        scope,
        value_norm: valueNorm.trim(),
        reason,
      });
      const entry = res.entry;
      setEntries((prev) => [
        entry,
        ...prev.filter(
          (item) => !(item.scope === entry.scope && item.value_norm === entry.value_norm),
        ),
      ]);
      setValueNorm('');
      setDncStatus('Do-not-contact entry added.');
    } catch (err) {
      setDncError(errorMessage(err));
    } finally {
      setDncBusy(false);
    }
  }

  return (
    <section className="panel panel-pad settings-section" aria-labelledby="dnc-heading">
      <h2 className="panel-title" id="dnc-heading">
        Do not contact
      </h2>
      <p className="hint panel-hint">
        Blocked addresses, numbers, people, and domains are never contacted.
      </p>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading do-not-contact list…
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
          {dncError && (
            <div className="alert" role="alert">
              <p>{dncError}</p>
            </div>
          )}
          {dncStatus && (
            <p className="form-status" role="status">
              {dncStatus}
            </p>
          )}
          {entries.length === 0 ? (
            <p className="empty-inline">
              No blocked contacts yet. Add an address or number to stop outreach to it.
            </p>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th>Scope</th>
                    <th>Value</th>
                    <th>Reason</th>
                    <th>Added</th>
                  </tr>
                </thead>
                <tbody>
                  {entries.map((entry) => (
                    <tr key={entry.id}>
                      <td>{dncScopeLabel(entry.scope)}</td>
                      <td className="mono">{entry.value_norm}</td>
                      <td>{dncReasonLabel(entry.reason)}</td>
                      <td>{entry.created_at ? formatDate(entry.created_at) : '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          <form className="dnc-form" onSubmit={handleAddDnc} noValidate>
            <h3 className="sub-heading">Add to the list</h3>
            <div className="field-row">
              <div className="field">
                <label htmlFor="dnc-scope">Scope</label>
                <select
                  id="dnc-scope"
                  value={scope}
                  onChange={(e) => setScope(e.target.value)}
                  disabled={dncBusy}
                >
                  {SCOPES.map((s) => (
                    <option key={s} value={s}>
                      {dncScopeLabel(s)}
                    </option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label htmlFor="dnc-reason">Reason</label>
                <select
                  id="dnc-reason"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                  disabled={dncBusy}
                >
                  {REASONS.map((r) => (
                    <option key={r} value={r}>
                      {dncReasonLabel(r)}
                    </option>
                  ))}
                </select>
              </div>
            </div>
            <div className="field">
              <label htmlFor="dnc-value">Value</label>
              <input
                id="dnc-value"
                type="text"
                value={valueNorm}
                onChange={(e) => {
                  setValueNorm(e.target.value);
                  if (dncErrors['dnc-value']) {
                    setDncErrors((p) => ({ ...p, 'dnc-value': '' }));
                  }
                }}
                disabled={dncBusy}
                aria-invalid={dncErrors['dnc-value'] ? true : undefined}
                aria-describedby={
                  dncErrors['dnc-value'] ? 'dnc-value-hint dnc-value-error' : 'dnc-value-hint'
                }
                required
              />
              {dncErrors['dnc-value'] && (
                <p className="field-error" id="dnc-value-error" aria-live="polite">
                  {dncErrors['dnc-value']}
                </p>
              )}
              <p className="hint" id="dnc-value-hint">
                An email address, phone number, person name, or domain.
              </p>
            </div>
            <div className="inline-actions">
              <button type="submit" className="btn btn-secondary" disabled={dncBusy}>
                {dncBusy ? 'Saving…' : 'Add entry'}
              </button>
            </div>
          </form>
        </>
      )}
    </section>
  );
}
