import { useMemo, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Dispute } from '../api';
import { disputeStateLabel, disputeTone, formatDate, formatMoney } from '../format';
import Badge from './Badge';

interface DisputesPanelProps {
  orgId: string;
  caseId: string;
  currency: string;
  disputes: Dispute[];
  onChanged: () => void;
}

type ResolveOutcome = 'creditor' | 'conceded' | 'escalated';

interface ResolutionDraft {
  outcome: ResolveOutcome;
  note: string;
}

export default function DisputesPanel({
  orgId,
  caseId,
  currency,
  disputes,
  onChanged,
}: DisputesPanelProps) {
  const [overrides, setOverrides] = useState<Record<string, Dispute>>({});
  const [open, setOpen] = useState(false);
  const [reason, setReason] = useState('');
  const [claimed, setClaimed] = useState('');
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [drafts, setDrafts] = useState<Record<string, ResolutionDraft>>({});
  const [busy, setBusy] = useState(false);
  const [actionId, setActionId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const combined = useMemo(() => {
    const map = new Map<string, Dispute>();
    for (const d of disputes) map.set(d.id, d);
    for (const d of Object.values(overrides)) map.set(d.id, d);
    return [...map.values()];
  }, [disputes, overrides]);

  function draftFor(id: string): ResolutionDraft {
    return drafts[id] ?? { outcome: 'creditor', note: '' };
  }

  function updateDraft(id: string, patch: Partial<ResolutionDraft>) {
    setDrafts((prev) => ({ ...prev, [id]: { ...draftFor(id), ...patch } }));
  }

  async function handleOpen(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    if (!reason.trim()) {
      next['dispute-reason'] = 'Describe what the debtor is disputing.';
    }
    let claimedCents = 0;
    if (claimed.trim()) {
      const value = Number(claimed);
      if (!Number.isFinite(value) || value < 0) {
        next['dispute-claimed'] = 'Enter an amount of 0 or more.';
      } else {
        claimedCents = Math.round(value * 100);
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
      const res = await api.openDispute(orgId, caseId, {
        reason: reason.trim(),
        claimed_cents: claimedCents,
      });
      setOverrides((prev) => ({ ...prev, [res.dispute.id]: res.dispute }));
      setReason('');
      setClaimed('');
      setOpen(false);
      setStatus('Dispute opened.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleResolve(dispute: Dispute) {
    const draft = draftFor(dispute.id);
    setActionId(dispute.id);
    setError(null);
    setStatus(null);
    try {
      const res = await api.resolveDispute(orgId, caseId, dispute.id, {
        outcome: draft.outcome,
        note: draft.note.trim(),
      });
      const updated = res.dispute.id ? res.dispute : { ...res.dispute, id: dispute.id };
      setOverrides((prev) => ({ ...prev, [updated.id]: updated }));
      setStatus('Dispute resolved.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setActionId(null);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="disputes-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="disputes-heading">
          Disputes
        </h2>
        {!open && (
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => {
              setOpen(true);
              setStatus(null);
              setErrors({});
            }}
          >
            Open dispute
          </button>
        )}
      </div>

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

      {combined.length === 0 ? (
        !open && (
          <p className="empty-inline">
            No disputes on this case. Open one when the debtor disputes the invoice or the amount.
          </p>
        )
      ) : (
        <ul className="record-list">
          {combined.map((d) => {
            const canResolve = d.state === 'open' || d.state === 'answered';
            const draft = draftFor(d.id);
            const outcomeId = `dispute-${d.id}-outcome`;
            const noteId = `dispute-${d.id}-note`;
            return (
              <li key={d.id} className="record-item">
                <div className="record-head">
                  <span className="record-title">{d.reason || 'Dispute'}</span>
                  <Badge tone={disputeTone(d.state)}>{disputeStateLabel(d.state)}</Badge>
                </div>
                <p className="record-meta">
                  {d.claimed_cents != null && (
                    <span className="num">
                      Claimed {formatMoney(d.claimed_cents, currency)}
                    </span>
                  )}
                  {d.opened_at && <span>Opened {formatDate(d.opened_at)}</span>}
                </p>
                {canResolve && (
                  <div className="resolve-form">
                    <div className="field-row">
                      <div className="field">
                        <label htmlFor={outcomeId}>Outcome</label>
                        <select
                          id={outcomeId}
                          value={draft.outcome}
                          onChange={(e) =>
                            updateDraft(d.id, {
                              outcome: e.target.value as ResolveOutcome,
                            })
                          }
                          disabled={actionId !== null}
                        >
                          <option value="creditor">Creditor position upheld</option>
                          <option value="conceded">Concede the dispute</option>
                          <option value="escalated">Escalate</option>
                        </select>
                      </div>
                      <div className="field">
                        <label htmlFor={noteId}>Note</label>
                        <input
                          id={noteId}
                          type="text"
                          value={draft.note}
                          onChange={(e) => updateDraft(d.id, { note: e.target.value })}
                          disabled={actionId !== null}
                        />
                      </div>
                    </div>
                    <div className="inline-actions">
                      <button
                        type="button"
                        className="btn btn-secondary"
                        onClick={() => handleResolve(d)}
                        disabled={actionId !== null}
                      >
                        {actionId === d.id ? 'Saving…' : 'Resolve dispute'}
                      </button>
                    </div>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {open && (
        <form className="inline-form" onSubmit={handleOpen} noValidate>
          <h3 className="sub-heading">Open a dispute</h3>
          <div className="field">
            <label htmlFor="dispute-reason">Reason</label>
            <textarea
              id="dispute-reason"
              rows={2}
              value={reason}
              onChange={(e) => {
                setReason(e.target.value);
                if (errors['dispute-reason']) {
                  setErrors((p) => ({ ...p, 'dispute-reason': '' }));
                }
              }}
              disabled={busy}
              aria-invalid={errors['dispute-reason'] ? true : undefined}
              aria-describedby={errors['dispute-reason'] ? 'dispute-reason-error' : undefined}
              required
            />
            {errors['dispute-reason'] && (
              <p className="field-error" id="dispute-reason-error" aria-live="polite">
                {errors['dispute-reason']}
              </p>
            )}
          </div>
          <div className="field">
            <label htmlFor="dispute-claimed">Claimed amount</label>
            <input
              id="dispute-claimed"
              type="number"
              min="0"
              step="0.01"
              inputMode="decimal"
              value={claimed}
              onChange={(e) => {
                setClaimed(e.target.value);
                if (errors['dispute-claimed']) {
                  setErrors((p) => ({ ...p, 'dispute-claimed': '' }));
                }
              }}
              disabled={busy}
              aria-invalid={errors['dispute-claimed'] ? true : undefined}
              aria-describedby={
                errors['dispute-claimed']
                  ? 'dispute-claimed-hint dispute-claimed-error'
                  : 'dispute-claimed-hint'
              }
            />
            {errors['dispute-claimed'] && (
              <p className="field-error" id="dispute-claimed-error" aria-live="polite">
                {errors['dispute-claimed']}
              </p>
            )}
            <p className="hint" id="dispute-claimed-hint">
              In dollars. Optional. Leave blank if the debtor did not name an amount.
            </p>
          </div>
          <div className="inline-actions">
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? 'Saving…' : 'Save dispute'}
            </button>
            <button
              type="button"
              className="btn btn-quiet"
              onClick={() => {
                setOpen(false);
                setErrors({});
                setError(null);
              }}
              disabled={busy}
            >
              Cancel
            </button>
          </div>
        </form>
      )}
    </section>
  );
}
