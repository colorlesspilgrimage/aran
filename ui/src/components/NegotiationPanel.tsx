import { useMemo, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type {
  Settlement,
  SettlementCheck,
  SettlementInstallment,
} from '../api';
import {
  formatDate,
  formatLabel,
  formatMoney,
  settlementKindLabel,
  settlementStateLabel,
  settlementTone,
} from '../format';
import Badge from './Badge';

interface NegotiationPanelProps {
  orgId: string;
  caseId: string;
  currency: string;
  settlements: Settlement[];
  onChanged: () => void;
}

interface InstallmentRow {
  key: number;
  amount: string;
  dueDate: string;
}

let installmentKeySeed = 0;
function nextInstallmentKey(): number {
  installmentKeySeed += 1;
  return installmentKeySeed;
}

function emptyRow(): InstallmentRow {
  return { key: nextInstallmentKey(), amount: '', dueDate: '' };
}

function termsInstallments(terms: unknown): SettlementInstallment[] {
  if (!terms || typeof terms !== 'object' || Array.isArray(terms)) return [];
  const raw = (terms as Record<string, unknown>).installments;
  if (!Array.isArray(raw)) return [];
  const rows: SettlementInstallment[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const rec = item as Record<string, unknown>;
    const amount = Number(rec.amount_cents);
    const due = typeof rec.due_date === 'string' ? rec.due_date : '';
    if (Number.isFinite(amount) && due) {
      rows.push({
        amount_cents: amount,
        due_date: due,
        state: typeof rec.state === 'string' ? rec.state : undefined,
      });
    }
  }
  return rows;
}

export default function NegotiationPanel({
  orgId,
  caseId,
  currency,
  settlements,
  onChanged,
}: NegotiationPanelProps) {
  const [overrides, setOverrides] = useState<Record<string, Settlement>>({});
  const [schedules, setSchedules] = useState<Record<string, SettlementInstallment[]>>({});

  const [open, setOpen] = useState(false);
  const [kind, setKind] = useState<'lump' | 'installments'>('lump');
  const [total, setTotal] = useState('');
  const [rows, setRows] = useState<InstallmentRow[]>(() => [emptyRow()]);
  const [lateFeeWaived, setLateFeeWaived] = useState(false);
  const [note, setNote] = useState('');
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [actionId, setActionId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const [check, setCheck] = useState<SettlementCheck | null>(null);
  const [approvalId, setApprovalId] = useState<string | null>(null);

  const combined = useMemo(() => {
    const map = new Map<string, Settlement>();
    for (const s of settlements) map.set(s.id, s);
    for (const s of Object.values(overrides)) map.set(s.id, s);
    return [...map.values()].sort((a, b) => {
      if (a.created_at && b.created_at && a.created_at !== b.created_at) {
        return a.created_at < b.created_at ? 1 : -1;
      }
      return (b.version ?? 0) - (a.version ?? 0);
    });
  }, [settlements, overrides]);

  function resetForm() {
    setKind('lump');
    setTotal('');
    setRows([emptyRow()]);
    setLateFeeWaived(false);
    setNote('');
    setErrors({});
  }

  function updateRow(key: number, patch: Partial<InstallmentRow>) {
    setRows((prev) => prev.map((r) => (r.key === key ? { ...r, ...patch } : r)));
  }

  function clearError(key: string) {
    setErrors((prev) => (prev[key] ? { ...prev, [key]: '' } : prev));
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    const parsedTotal = Number(total);
    if (!total.trim() || !Number.isFinite(parsedTotal) || parsedTotal <= 0) {
      next['neg-total'] = 'Enter a total greater than zero.';
    }
    if (kind === 'installments') {
      if (rows.length === 0) {
        next['neg-installments'] = 'Add at least one instalment.';
      }
      rows.forEach((row, i) => {
        const amount = Number(row.amount);
        if (!row.amount.trim() || !Number.isFinite(amount) || amount <= 0) {
          next[`neg-inst-${i}-amount`] = 'Enter an amount greater than zero.';
        }
        if (!row.dueDate) {
          next[`neg-inst-${i}-date`] = 'Enter a due date.';
        }
      });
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
      const res = await api.proposeSettlement(orgId, caseId, {
        kind,
        total_cents: Math.round(parsedTotal * 100),
        installments:
          kind === 'installments'
            ? rows.map((row) => ({
                amount_cents: Math.round(Number(row.amount) * 100),
                due_date: row.dueDate,
              }))
            : [],
        late_fee_waived: lateFeeWaived,
        note: note.trim(),
      });
      setCheck(res.check);
      setApprovalId(res.approval_id ?? null);
      setOverrides((prev) => ({ ...prev, [res.settlement.id]: res.settlement }));
      if (res.settlement.installments && res.settlement.installments.length > 0) {
        setSchedules((prev) => ({
          ...prev,
          [res.settlement.id]: res.settlement.installments ?? [],
        }));
      }
      setOpen(false);
      resetForm();
      setStatus('Settlement proposal saved.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleAccept(settlement: Settlement) {
    setActionId(settlement.id);
    setError(null);
    setStatus(null);
    try {
      const res = await api.acceptSettlement(orgId, caseId, settlement.id);
      const updated = res.settlement.id ? res.settlement : { ...res.settlement, id: settlement.id };
      setOverrides((prev) => ({ ...prev, [updated.id]: updated }));
      if (res.installments && res.installments.length > 0) {
        setSchedules((prev) => ({ ...prev, [updated.id]: res.installments }));
      }
      setStatus('Settlement accepted.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setActionId(null);
    }
  }

  async function handleVoid(settlement: Settlement) {
    setActionId(settlement.id);
    setError(null);
    setStatus(null);
    try {
      const res = await api.voidSettlement(orgId, caseId, settlement.id);
      const updated = res.settlement.id ? res.settlement : { ...res.settlement, id: settlement.id };
      setOverrides((prev) => ({ ...prev, [updated.id]: updated }));
      setStatus('Settlement voided.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setActionId(null);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="negotiation-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="negotiation-heading">
          Negotiation
        </h2>
        {!open && (
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => {
              resetForm();
              setOpen(true);
              setStatus(null);
            }}
          >
            New proposal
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

      {check && (
        <div className="check-result">
          <div className="check-head">
            <h3 className="sub-heading">Mandate check</h3>
            <Badge tone={check.allowed ? 'good' : 'serious'}>
              {check.allowed ? 'Within mandate' : 'Outside mandate'}
            </Badge>
          </div>
          {check.needs_approval && (
            <div className="notice">
              <Badge tone="attention">Needs approval</Badge>
              <p>
                This proposal needs approval before it can be accepted.
                {approvalId ? ` Approval ${approvalId} was raised.` : ''}
              </p>
            </div>
          )}
          <dl className="facts check-facts">
            <div>
              <dt>Floor amount</dt>
              <dd className="num">{formatMoney(check.floor_cents, currency)}</dd>
            </div>
            <div>
              <dt>Written off</dt>
              <dd className="num">{formatMoney(check.written_off_cents, currency)}</dd>
            </div>
          </dl>
          {check.reasons.length > 0 ? (
            <ul className="check-reasons">
              {check.reasons.map((reason, i) => (
                <li key={`${reason}-${i}`}>{reason}</li>
              ))}
            </ul>
          ) : (
            <p className="empty-inline">No mandate limits were crossed.</p>
          )}
        </div>
      )}

      {combined.length === 0 ? (
        !open && (
          <p className="empty-inline">
            No settlement proposals yet. Propose a lump sum or an instalment plan when the debtor
            can pay part of the balance.
          </p>
        )
      ) : (
        <ul className="record-list">
          {combined.map((s) => {
            const schedule =
              schedules[s.id] ??
              (s.installments && s.installments.length > 0
                ? s.installments
                : termsInstallments(s.terms));
            const canAccept = s.state === 'proposed';
            const canVoid = s.state !== 'voided' && s.state !== 'completed';
            return (
              <li key={s.id} className="record-item">
                <div className="record-head">
                  <span className="record-title num">
                    {s.total_cents != null ? formatMoney(s.total_cents, currency) : 'Settlement'}
                  </span>
                  <Badge tone={settlementTone(s.state)}>{settlementStateLabel(s.state)}</Badge>
                </div>
                <p className="record-meta">
                  {s.kind && <span>{settlementKindLabel(s.kind)}</span>}
                  {s.version != null && <span>Version {s.version}</span>}
                  {s.written_off_cents != null && s.written_off_cents > 0 && (
                    <span className="num">
                      Written off {formatMoney(s.written_off_cents, currency)}
                    </span>
                  )}
                  {s.created_at && <span>Created {formatDate(s.created_at)}</span>}
                </p>
                {(canAccept || canVoid) && (
                  <div className="approval-actions">
                    {canAccept && (
                      <button
                        type="button"
                        className="btn btn-secondary"
                        onClick={() => handleAccept(s)}
                        disabled={actionId !== null}
                      >
                        {actionId === s.id ? 'Saving…' : 'Accept'}
                      </button>
                    )}
                    {canVoid && (
                      <button
                        type="button"
                        className="btn btn-quiet"
                        onClick={() => handleVoid(s)}
                        disabled={actionId !== null}
                      >
                        Void
                      </button>
                    )}
                  </div>
                )}
                {schedule.length > 0 && (
                  <div className="schedule-block">
                    <h3 className="sub-heading">Instalment schedule</h3>
                    <div className="table-wrap">
                      <table className="table" aria-label="Instalment schedule">
                        <thead>
                          <tr>
                            <th>Due date</th>
                            <th className="num">Amount</th>
                            <th>State</th>
                          </tr>
                        </thead>
                        <tbody>
                          {schedule.map((inst, i) => (
                            <tr key={`${inst.id ?? inst.due_date}-${i}`}>
                              <td>{formatDate(inst.due_date)}</td>
                              <td className="num">{formatMoney(inst.amount_cents, currency)}</td>
                              <td>{formatLabel(inst.state || 'due')}</td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </div>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      {open && (
        <form className="inline-form" onSubmit={handleSubmit} noValidate>
          <h3 className="sub-heading">New settlement proposal</h3>
          <div className="field-row">
            <div className="field">
              <label htmlFor="neg-kind">Kind</label>
              <select
                id="neg-kind"
                name="kind"
                value={kind}
                onChange={(e) => setKind(e.target.value === 'installments' ? 'installments' : 'lump')}
                disabled={busy}
              >
                <option value="lump">Lump sum</option>
                <option value="installments">Instalments</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor="neg-total">Total</label>
              <input
                id="neg-total"
                type="number"
                min="0"
                step="0.01"
                inputMode="decimal"
                value={total}
                onChange={(e) => {
                  setTotal(e.target.value);
                  clearError('neg-total');
                }}
                disabled={busy}
                aria-invalid={errors['neg-total'] ? true : undefined}
                aria-describedby={errors['neg-total'] ? 'neg-total-hint neg-total-error' : 'neg-total-hint'}
                required
              />
              {errors['neg-total'] && (
                <p className="field-error" id="neg-total-error" aria-live="polite">
                  {errors['neg-total']}
                </p>
              )}
              <p className="hint" id="neg-total-hint">
                In dollars. Total the debtor would pay under this proposal.
              </p>
            </div>
          </div>

          {kind === 'installments' && (
            <fieldset className="field-group">
              <legend>Instalments</legend>
              <p className="hint group-hint">
                Each instalment has an amount and a due date.
              </p>
              <div className="instalment-list">
                {rows.map((row, i) => {
                  const amountKey = `neg-inst-${i}-amount`;
                  const dateKey = `neg-inst-${i}-date`;
                  return (
                    <div className="instalment-row" key={row.key}>
                      <div className="field">
                        <label htmlFor={amountKey}>Instalment {i + 1} amount</label>
                        <input
                          id={amountKey}
                          type="number"
                          min="0"
                          step="0.01"
                          inputMode="decimal"
                          value={row.amount}
                          onChange={(e) => {
                            updateRow(row.key, { amount: e.target.value });
                            clearError(amountKey);
                          }}
                          disabled={busy}
                          aria-invalid={errors[amountKey] ? true : undefined}
                          aria-describedby={errors[amountKey] ? `${amountKey}-error` : undefined}
                        />
                        {errors[amountKey] && (
                          <p className="field-error" id={`${amountKey}-error`} aria-live="polite">
                            {errors[amountKey]}
                          </p>
                        )}
                      </div>
                      <div className="field">
                        <label htmlFor={dateKey}>Instalment {i + 1} due date</label>
                        <input
                          id={dateKey}
                          type="date"
                          value={row.dueDate}
                          onChange={(e) => {
                            updateRow(row.key, { dueDate: e.target.value });
                            clearError(dateKey);
                          }}
                          disabled={busy}
                          aria-invalid={errors[dateKey] ? true : undefined}
                          aria-describedby={errors[dateKey] ? `${dateKey}-error` : undefined}
                        />
                        {errors[dateKey] && (
                          <p className="field-error" id={`${dateKey}-error`} aria-live="polite">
                            {errors[dateKey]}
                          </p>
                        )}
                      </div>
                      <button
                        type="button"
                        className="btn btn-quiet"
                        onClick={() => setRows((prev) => prev.filter((r) => r.key !== row.key))}
                        disabled={busy || rows.length <= 1}
                        aria-label={`Remove instalment ${i + 1}`}
                      >
                        Remove
                      </button>
                    </div>
                  );
                })}
              </div>
              {errors['neg-installments'] && (
                <p className="field-error" role="alert">
                  {errors['neg-installments']}
                </p>
              )}
              <div className="inline-actions">
                <button
                  type="button"
                  className="btn btn-secondary"
                  onClick={() => setRows((prev) => [...prev, emptyRow()])}
                  disabled={busy}
                >
                  Add instalment
                </button>
              </div>
            </fieldset>
          )}

          <div className="field-check">
            <input
              id="neg-late-fee"
              type="checkbox"
              checked={lateFeeWaived}
              onChange={(e) => setLateFeeWaived(e.target.checked)}
              disabled={busy}
            />
            <div>
              <label htmlFor="neg-late-fee">Waive late fees</label>
              <p className="hint">Drop accrued late fees as part of the settlement.</p>
            </div>
          </div>
          <div className="field">
            <label htmlFor="neg-note">Note</label>
            <textarea
              id="neg-note"
              rows={2}
              value={note}
              onChange={(e) => setNote(e.target.value)}
              disabled={busy}
              aria-describedby="neg-note-hint"
            />
            <p className="hint" id="neg-note-hint">
              Optional. Context for the approver or the case record.
            </p>
          </div>
          <div className="inline-actions">
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? 'Saving…' : 'Save proposal'}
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
