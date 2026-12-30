import { useCallback, useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Mandate } from '../api';
import { formatBps, formatDate, formatMoney } from '../format';
import Badge from './Badge';

interface MandatePanelProps {
  orgId: string;
  caseId: string;
  currency: string;
  onChanged: () => void;
}

interface MandateForm {
  floor: string;
  installments: string;
  termDays: string;
  discountPct: string;
  lateFeeWaiver: boolean;
  expiresAt: string;
}

function formFromMandate(mandate: Mandate | null): MandateForm {
  return {
    floor: mandate ? String(mandate.floor_cents / 100) : '',
    installments: mandate ? String(mandate.max_installments) : '1',
    termDays: mandate ? String(mandate.max_term_days) : '0',
    discountPct: mandate ? String(mandate.max_discount_bps / 100) : '0',
    lateFeeWaiver: mandate?.allow_late_fee_waiver ?? false,
    expiresAt: mandate?.expires_at ?? '',
  };
}

function mergeHistory(list: Mandate[], next: Mandate): Mandate[] {
  const byVersion = new Map<number, Mandate>();
  for (const item of [...list, next]) {
    byVersion.set(item.version, item);
  }
  return [...byVersion.values()].sort((a, b) => b.version - a.version);
}

export default function MandatePanel({
  orgId,
  caseId,
  currency,
  onChanged,
}: MandatePanelProps) {
  const [mandate, setMandate] = useState<Mandate | null>(null);
  const [history, setHistory] = useState<Mandate[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [open, setOpen] = useState(false);
  const [form, setForm] = useState<MandateForm>(() => formFromMandate(null));
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    api
      .getMandate(orgId, caseId)
      .then((res) => {
        if (cancelled) return;
        setMandate(res.mandate ?? null);
        setHistory(res.history ?? []);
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
  }, [orgId, caseId, reloadKey]);

  const startEdit = useCallback(() => {
    setForm(formFromMandate(mandate));
    setErrors({});
    setSaveError(null);
    setStatus(null);
    setOpen(true);
  }, [mandate]);

  function update(patch: Partial<MandateForm>) {
    setForm((prev) => ({ ...prev, ...patch }));
  }

  function clearError(key: string) {
    setErrors((prev) => (prev[key] ? { ...prev, [key]: '' } : prev));
  }

  async function handleSave(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    const floor = Number(form.floor);
    if (!form.floor.trim() || !Number.isFinite(floor) || floor < 0) {
      next['mand-floor'] = 'Enter a floor amount of 0 or more.';
    }
    const installments = Number(form.installments);
    if (!/^\d+$/.test(form.installments.trim()) || installments < 1) {
      next['mand-installments'] = 'Enter 1 or more instalments.';
    }
    const termDays = Number(form.termDays);
    if (!/^\d+$/.test(form.termDays.trim())) {
      next['mand-term'] = 'Enter 0 or more days.';
    }
    const discountPct = Number(form.discountPct);
    if (
      !form.discountPct.trim() ||
      !Number.isFinite(discountPct) ||
      discountPct < 0 ||
      discountPct > 100
    ) {
      next['mand-discount'] = 'Enter a discount between 0 and 100 percent.';
    }
    setErrors(next);
    const first = Object.keys(next)[0];
    if (first) {
      document.getElementById(first)?.focus();
      return;
    }
    setBusy(true);
    setSaveError(null);
    setStatus(null);
    try {
      const res = await api.saveMandate(orgId, caseId, {
        floor_cents: Math.round(floor * 100),
        max_installments: installments,
        max_term_days: termDays,
        max_discount_bps: Math.round(discountPct * 100),
        allow_late_fee_waiver: form.lateFeeWaiver,
        expires_at: form.expiresAt,
      });
      setMandate(res.mandate);
      setHistory((prev) => mergeHistory(prev, res.mandate));
      setOpen(false);
      setStatus(`Mandate saved as version ${res.mandate.version}.`);
      onChanged();
    } catch (err) {
      setSaveError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function describedBy(key: string, hintId: string): string {
    return errors[key] ? `${hintId} ${key}-error` : hintId;
  }

  return (
    <section className="panel panel-pad" aria-labelledby="mandate-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="mandate-heading">
          Mandate
        </h2>
        {!loading && !loadError && !open && (
          <button type="button" className="btn btn-secondary" onClick={startEdit}>
            {mandate ? 'Edit mandate' : 'Set mandate'}
          </button>
        )}
      </div>

      {saveError && (
        <div className="alert" role="alert">
          <p>{saveError}</p>
        </div>
      )}
      {status && (
        <p className="form-status" role="status">
          {status}
        </p>
      )}

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading mandate…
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
          {mandate ? (
            <div className="mandate-summary">
              <div className="record-head">
                <span className="record-title">Current mandate</span>
                <Badge tone="neutral">Version {mandate.version}</Badge>
              </div>
              <dl className="facts mandate-facts">
                <div>
                  <dt>Floor amount</dt>
                  <dd className="num">{formatMoney(mandate.floor_cents, currency)}</dd>
                </div>
                <div>
                  <dt>Max instalments</dt>
                  <dd className="num">{mandate.max_installments}</dd>
                </div>
                <div>
                  <dt>Max term</dt>
                  <dd className="num">{mandate.max_term_days} days</dd>
                </div>
                <div>
                  <dt>Max discount</dt>
                  <dd className="num">{formatBps(mandate.max_discount_bps)}</dd>
                </div>
                <div>
                  <dt>Late fee waiver</dt>
                  <dd>{mandate.allow_late_fee_waiver ? 'Allowed' : 'Not allowed'}</dd>
                </div>
                <div>
                  <dt>Expires</dt>
                  <dd>{mandate.expires_at ? formatDate(mandate.expires_at) : 'No expiry'}</dd>
                </div>
              </dl>
              {(mandate.created_by || mandate.created_at) && (
                <p className="record-meta">
                  {mandate.created_by ? `Set by ${mandate.created_by}` : ''}
                  {mandate.created_by && mandate.created_at ? ' · ' : ''}
                  {mandate.created_at ? formatDate(mandate.created_at) : ''}
                </p>
              )}
            </div>
          ) : (
            !open && (
              <p className="empty-inline">
                No mandate is set for this case. Set one to cap what the agent may accept without a
                second approval.
              </p>
            )
          )}

          <h3 className="sub-heading">Mandate history</h3>
          {history.length === 0 ? (
            <p className="empty-inline">No mandate versions recorded yet.</p>
          ) : (
            <ul className="record-list">
              {[...history]
                .sort((a, b) => b.version - a.version)
                .map((item) => (
                  <li key={`${item.id ?? item.version}`} className="record-item record-item-compact">
                    <div className="record-head">
                      <span className="record-title">Version {item.version}</span>
                      {mandate && item.version === mandate.version && (
                        <Badge tone="active">Current</Badge>
                      )}
                    </div>
                    <p className="record-meta num">
                      <span>Floor {formatMoney(item.floor_cents, currency)}</span>
                      <span>{item.max_installments} instalments</span>
                      <span>{item.max_term_days} days</span>
                      <span>{formatBps(item.max_discount_bps)} off</span>
                    </p>
                    <p className="record-meta">
                      {item.created_at ? `Created ${formatDate(item.created_at)}` : 'Created date unknown'}
                      {item.created_by ? ` by ${item.created_by}` : ''}
                    </p>
                  </li>
                ))}
            </ul>
          )}

          {open && (
            <form className="inline-form" onSubmit={handleSave} noValidate>
              <h3 className="sub-heading">Edit mandate</h3>
              <p className="hint panel-hint">
                Each save creates a new version. The agent checks every settlement against the
                current version.
              </p>
              <div className="field-row">
                <div className="field">
                  <label htmlFor="mand-floor">Floor amount</label>
                  <input
                    id="mand-floor"
                    type="number"
                    min="0"
                    step="0.01"
                    inputMode="decimal"
                    value={form.floor}
                    onChange={(e) => {
                      update({ floor: e.target.value });
                      clearError('mand-floor');
                    }}
                    disabled={busy}
                    aria-invalid={errors['mand-floor'] ? true : undefined}
                    aria-describedby={describedBy('mand-floor', 'mand-floor-hint')}
                    required
                  />
                  {errors['mand-floor'] && (
                    <p className="field-error" id="mand-floor-error" aria-live="polite">
                      {errors['mand-floor']}
                    </p>
                  )}
                  <p className="hint" id="mand-floor-hint">
                    In dollars. The lowest total the agent may accept.
                  </p>
                </div>
                <div className="field">
                  <label htmlFor="mand-discount">Max discount (%)</label>
                  <input
                    id="mand-discount"
                    type="number"
                    min="0"
                    max="100"
                    step="0.01"
                    inputMode="decimal"
                    value={form.discountPct}
                    onChange={(e) => {
                      update({ discountPct: e.target.value });
                      clearError('mand-discount');
                    }}
                    disabled={busy}
                    aria-invalid={errors['mand-discount'] ? true : undefined}
                    aria-describedby={describedBy('mand-discount', 'mand-discount-hint')}
                    required
                  />
                  {errors['mand-discount'] && (
                    <p className="field-error" id="mand-discount-error" aria-live="polite">
                      {errors['mand-discount']}
                    </p>
                  )}
                  <p className="hint" id="mand-discount-hint">
                    The largest reduction from the balance the agent may offer.
                  </p>
                </div>
              </div>
              <div className="field-row">
                <div className="field">
                  <label htmlFor="mand-installments">Max instalments</label>
                  <input
                    id="mand-installments"
                    type="number"
                    min="1"
                    step="1"
                    value={form.installments}
                    onChange={(e) => {
                      update({ installments: e.target.value });
                      clearError('mand-installments');
                    }}
                    disabled={busy}
                    aria-invalid={errors['mand-installments'] ? true : undefined}
                    aria-describedby={describedBy('mand-installments', 'mand-installments-hint')}
                    required
                  />
                  {errors['mand-installments'] && (
                    <p className="field-error" id="mand-installments-error" aria-live="polite">
                      {errors['mand-installments']}
                    </p>
                  )}
                  <p className="hint" id="mand-installments-hint">
                    Most payments allowed in an instalment plan.
                  </p>
                </div>
                <div className="field">
                  <label htmlFor="mand-term">Max term (days)</label>
                  <input
                    id="mand-term"
                    type="number"
                    min="0"
                    step="1"
                    value={form.termDays}
                    onChange={(e) => {
                      update({ termDays: e.target.value });
                      clearError('mand-term');
                    }}
                    disabled={busy}
                    aria-invalid={errors['mand-term'] ? true : undefined}
                    aria-describedby={describedBy('mand-term', 'mand-term-hint')}
                    required
                  />
                  {errors['mand-term'] && (
                    <p className="field-error" id="mand-term-error" aria-live="polite">
                      {errors['mand-term']}
                    </p>
                  )}
                  <p className="hint" id="mand-term-hint">
                    Days from today that the plan may run.
                  </p>
                </div>
              </div>
              <div className="field">
                <label htmlFor="mand-expires">Expires on</label>
                <input
                  id="mand-expires"
                  type="date"
                  value={form.expiresAt}
                  onChange={(e) => update({ expiresAt: e.target.value })}
                  disabled={busy}
                  aria-describedby="mand-expires-hint"
                />
                <p className="hint" id="mand-expires-hint">
                  Optional. After this date the agent asks for a new mandate.
                </p>
              </div>
              <div className="field-check">
                <input
                  id="mand-waiver"
                  type="checkbox"
                  checked={form.lateFeeWaiver}
                  onChange={(e) => update({ lateFeeWaiver: e.target.checked })}
                  disabled={busy}
                  aria-describedby="mand-waiver-hint"
                />
                <div>
                  <label htmlFor="mand-waiver">Allow late fee waiver</label>
                  <p className="hint" id="mand-waiver-hint">
                    Let the agent drop late fees as part of a settlement.
                  </p>
                </div>
              </div>
              <div className="inline-actions">
                <button type="submit" className="btn btn-primary" disabled={busy}>
                  {busy ? 'Saving…' : 'Save mandate'}
                </button>
                <button
                  type="button"
                  className="btn btn-quiet"
                  onClick={() => {
                    setOpen(false);
                    setErrors({});
                    setSaveError(null);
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
