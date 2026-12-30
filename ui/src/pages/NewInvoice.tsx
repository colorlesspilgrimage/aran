import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Debtor } from '../api';

interface NewInvoiceProps {
  orgId: string;
  onCreated: (caseId: string) => void;
  onCancel: () => void;
}

type FieldKey = 'number' | 'debtor' | 'amount' | 'issue_date' | 'due_date';
type FieldErrors = Partial<Record<FieldKey, string>>;

const FIELD_IDS: Record<FieldKey, string> = {
  number: 'inv-number',
  debtor: 'inv-debtor',
  amount: 'inv-amount',
  issue_date: 'inv-issue-date',
  due_date: 'inv-due-date',
};

const FIELD_ORDER: FieldKey[] = ['number', 'debtor', 'amount', 'issue_date', 'due_date'];

function today(): string {
  return new Date().toISOString().slice(0, 10);
}

export default function NewInvoice({ orgId, onCreated, onCancel }: NewInvoiceProps) {
  const [debtors, setDebtors] = useState<Debtor[]>([]);
  const [debtorsLoading, setDebtorsLoading] = useState(true);
  const [debtorsError, setDebtorsError] = useState<string | null>(null);
  const [debtorsReload, setDebtorsReload] = useState(0);

  const [number, setNumber] = useState('');
  const [debtorId, setDebtorId] = useState('');
  const [amount, setAmount] = useState('');
  const [currency, setCurrency] = useState('USD');
  const [issueDate, setIssueDate] = useState(today());
  const [dueDate, setDueDate] = useState('');
  const [description, setDescription] = useState('');

  const [errors, setErrors] = useState<FieldErrors>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [showNewDebtor, setShowNewDebtor] = useState(false);
  const [newDebtorKind, setNewDebtorKind] = useState('business');
  const [newDebtorName, setNewDebtorName] = useState('');
  const [newDebtorLegalName, setNewDebtorLegalName] = useState('');
  const [debtorNameError, setDebtorNameError] = useState<string | null>(null);
  const [debtorApiError, setDebtorApiError] = useState<string | null>(null);
  const [debtorBusy, setDebtorBusy] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setDebtorsLoading(true);
    setDebtorsError(null);
    api
      .listDebtors(orgId)
      .then((res) => {
        if (cancelled) return;
        setDebtors(res.debtors);
        if (res.debtors.length === 0) setShowNewDebtor(true);
      })
      .catch((err: unknown) => {
        if (!cancelled) setDebtorsError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setDebtorsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [orgId, debtorsReload]);

  function clearError(key: FieldKey) {
    setErrors((prev) => (prev[key] ? { ...prev, [key]: undefined } : prev));
  }

  async function handleCreateDebtor() {
    if (!newDebtorName.trim()) {
      setDebtorNameError("Enter the debtor's name.");
      document.getElementById('new-debtor-name')?.focus();
      return;
    }
    setDebtorBusy(true);
    setDebtorNameError(null);
    setDebtorApiError(null);
    try {
      const res = await api.createDebtor(orgId, {
        kind: newDebtorKind,
        name: newDebtorName.trim(),
        legal_name: newDebtorLegalName.trim(),
      });
      setDebtors((prev) => [...prev, res.debtor]);
      setDebtorId(res.debtor.id);
      clearError('debtor');
      setShowNewDebtor(false);
      setNewDebtorName('');
      setNewDebtorLegalName('');
    } catch (err) {
      setDebtorApiError(errorMessage(err));
    } finally {
      setDebtorBusy(false);
    }
  }

  function validate(): FieldErrors {
    const next: FieldErrors = {};
    if (!number.trim()) {
      next.number = 'Enter an invoice number.';
    }
    if (!debtorId) {
      next.debtor = showNewDebtor
        ? 'Save the new debtor first so it can be attached to this invoice.'
        : 'Choose a debtor, or add a new one.';
    }
    const parsed = Number(amount);
    if (!amount.trim() || !Number.isFinite(parsed) || parsed <= 0) {
      next.amount = 'Enter an amount greater than zero.';
    }
    if (!issueDate) {
      next.issue_date = 'Enter the issue date.';
    }
    if (!dueDate) {
      next.due_date = 'Enter the due date.';
    } else if (issueDate && dueDate < issueDate) {
      next.due_date = "The due date can't be before the issue date.";
    }
    return next;
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const next = validate();
    setErrors(next);
    const first = FIELD_ORDER.find((key) => next[key]);
    if (first) {
      const targetId = first === 'debtor' && showNewDebtor ? 'new-debtor-name' : FIELD_IDS[first];
      document.getElementById(targetId)?.focus();
      return;
    }
    const parsed = Number(amount);
    setBusy(true);
    setError(null);
    try {
      const res = await api.createInvoice(orgId, {
        number: number.trim(),
        debtor_id: debtorId,
        amount_cents: Math.round(parsed * 100),
        currency: currency.trim().toUpperCase() || 'USD',
        issue_date: issueDate,
        due_date: dueDate,
        description: description.trim(),
      });
      onCreated(res.case.id);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="page">
      <button type="button" className="back-link" onClick={onCancel}>
        Back to cases
      </button>

      <div className="page-head">
        <div>
          <h1 className="page-title">New invoice</h1>
          <p className="page-sub">
            Enter the invoice and the debtor it belongs to. Creating it opens a case.
          </p>
        </div>
      </div>

      {error && (
        <div className="alert" role="alert">
          <p>{error}</p>
        </div>
      )}

      <div className="form-layout">
        <form className="panel panel-pad" onSubmit={handleSubmit} noValidate>
          <div className="field">
            <label htmlFor="inv-number">Invoice number</label>
            <input
              id="inv-number"
              type="text"
              name="number"
              value={number}
              onChange={(e) => {
                setNumber(e.target.value);
                clearError('number');
              }}
              disabled={busy}
              aria-invalid={errors.number ? true : undefined}
              aria-describedby={errors.number ? 'inv-number-error' : undefined}
              required
            />
            {errors.number && (
              <p className="field-error" id="inv-number-error" aria-live="polite">
                {errors.number}
              </p>
            )}
          </div>

          <fieldset className="field-group">
            <legend>Debtor</legend>
            {debtorsError && (
              <div className="alert" role="alert">
                <p>{debtorsError}</p>
                <button
                  type="button"
                  className="btn btn-secondary"
                  onClick={() => setDebtorsReload((key) => key + 1)}
                >
                  Try again
                </button>
              </div>
            )}

            {showNewDebtor ? (
              <div>
                {debtorApiError && (
                  <div className="alert" role="alert">
                    <p>{debtorApiError}</p>
                  </div>
                )}
                <div className="field">
                  <label htmlFor="new-debtor-kind">Kind</label>
                  <select
                    id="new-debtor-kind"
                    value={newDebtorKind}
                    onChange={(e) => setNewDebtorKind(e.target.value)}
                    disabled={debtorBusy}
                  >
                    <option value="business">Business</option>
                    <option value="consumer">Consumer</option>
                  </select>
                </div>
                <div className="field">
                  <label htmlFor="new-debtor-name">Name</label>
                  <input
                    id="new-debtor-name"
                    type="text"
                    value={newDebtorName}
                    onChange={(e) => {
                      setNewDebtorName(e.target.value);
                      if (debtorNameError) setDebtorNameError(null);
                    }}
                    disabled={debtorBusy}
                    aria-invalid={debtorNameError ? true : undefined}
                    aria-describedby={debtorNameError ? 'new-debtor-name-error' : undefined}
                  />
                  {debtorNameError && (
                    <p className="field-error" id="new-debtor-name-error" aria-live="polite">
                      {debtorNameError}
                    </p>
                  )}
                </div>
                <div className="field">
                  <label htmlFor="new-debtor-legal">Legal name</label>
                  <input
                    id="new-debtor-legal"
                    type="text"
                    value={newDebtorLegalName}
                    onChange={(e) => setNewDebtorLegalName(e.target.value)}
                    disabled={debtorBusy}
                    aria-describedby="new-debtor-legal-hint"
                  />
                  <p className="hint" id="new-debtor-legal-hint">
                    Optional. Leave blank to use the name above.
                  </p>
                </div>
                <div className="inline-actions">
                  <button
                    type="button"
                    className="btn btn-secondary"
                    onClick={handleCreateDebtor}
                    disabled={debtorBusy}
                  >
                    {debtorBusy ? 'Saving debtor…' : 'Save debtor'}
                  </button>
                  <button
                    type="button"
                    className="btn btn-quiet"
                    onClick={() => {
                      setShowNewDebtor(false);
                      setDebtorNameError(null);
                      setDebtorApiError(null);
                    }}
                    disabled={debtorBusy}
                  >
                    Cancel
                  </button>
                </div>
              </div>
            ) : (
              <>
                {debtorsLoading ? (
                  <p className="hint" role="status">
                    Loading debtors…
                  </p>
                ) : debtors.length === 0 ? (
                  <p className="hint">
                    No debtors yet. Add one so this invoice has someone to bill.
                  </p>
                ) : (
                  <div className="field">
                    <select
                      id="inv-debtor"
                      name="debtor_id"
                      aria-label="Debtor"
                      value={debtorId}
                      onChange={(e) => {
                        setDebtorId(e.target.value);
                        clearError('debtor');
                      }}
                      disabled={busy}
                      aria-invalid={errors.debtor ? true : undefined}
                      aria-describedby={errors.debtor ? 'inv-debtor-error' : undefined}
                    >
                      <option value="">Select a debtor</option>
                      {debtors.map((d) => (
                        <option key={d.id} value={d.id}>
                          {d.name} ({d.kind})
                        </option>
                      ))}
                    </select>
                    {errors.debtor && (
                      <p className="field-error" id="inv-debtor-error" aria-live="polite">
                        {errors.debtor}
                      </p>
                    )}
                  </div>
                )}
                {!debtorsLoading && (
                  <button
                    type="button"
                    className="link-btn"
                    onClick={() => {
                      setShowNewDebtor(true);
                      setDebtorNameError(null);
                      setDebtorApiError(null);
                    }}
                  >
                    Add a new debtor
                  </button>
                )}
              </>
            )}

            {showNewDebtor && errors.debtor && (
              <p className="field-error" id="inv-debtor-error" aria-live="polite">
                {errors.debtor}
              </p>
            )}
          </fieldset>

          <div className="field-row field-row-amount">
            <div className="field">
              <label htmlFor="inv-amount">Amount</label>
              <input
                id="inv-amount"
                type="number"
                name="amount"
                min="0"
                step="0.01"
                inputMode="decimal"
                value={amount}
                onChange={(e) => {
                  setAmount(e.target.value);
                  clearError('amount');
                }}
                disabled={busy}
                aria-invalid={errors.amount ? true : undefined}
                aria-describedby={errors.amount ? 'inv-amount-hint inv-amount-error' : 'inv-amount-hint'}
                required
              />
              {errors.amount && (
                <p className="field-error" id="inv-amount-error" aria-live="polite">
                  {errors.amount}
                </p>
              )}
              <p className="hint" id="inv-amount-hint">
                In the invoice currency, for example 1250.00.
              </p>
            </div>
            <div className="field field-narrow">
              <label htmlFor="inv-currency">Currency</label>
              <input
                id="inv-currency"
                type="text"
                name="currency"
                value={currency}
                onChange={(e) => setCurrency(e.target.value)}
                disabled={busy}
                required
              />
            </div>
          </div>

          <div className="field-row">
            <div className="field">
              <label htmlFor="inv-issue-date">Issue date</label>
              <input
                id="inv-issue-date"
                type="date"
                name="issue_date"
                value={issueDate}
                onChange={(e) => {
                  setIssueDate(e.target.value);
                  clearError('issue_date');
                }}
                disabled={busy}
                aria-invalid={errors.issue_date ? true : undefined}
                aria-describedby={errors.issue_date ? 'inv-issue-date-error' : undefined}
                required
              />
              {errors.issue_date && (
                <p className="field-error" id="inv-issue-date-error" aria-live="polite">
                  {errors.issue_date}
                </p>
              )}
            </div>
            <div className="field">
              <label htmlFor="inv-due-date">Due date</label>
              <input
                id="inv-due-date"
                type="date"
                name="due_date"
                value={dueDate}
                onChange={(e) => {
                  setDueDate(e.target.value);
                  clearError('due_date');
                }}
                disabled={busy}
                aria-invalid={errors.due_date ? true : undefined}
                aria-describedby={errors.due_date ? 'inv-due-date-error' : undefined}
                required
              />
              {errors.due_date && (
                <p className="field-error" id="inv-due-date-error" aria-live="polite">
                  {errors.due_date}
                </p>
              )}
            </div>
          </div>

          <div className="field">
            <label htmlFor="inv-description">Description</label>
            <textarea
              id="inv-description"
              name="description"
              rows={3}
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              disabled={busy}
              aria-describedby="inv-description-hint"
            />
            <p className="hint" id="inv-description-hint">
              Optional. A short note about what this invoice covers.
            </p>
          </div>

          <div className="form-actions">
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? 'Creating invoice…' : 'Create invoice'}
            </button>
            <button type="button" className="btn btn-secondary" onClick={onCancel} disabled={busy}>
              Cancel
            </button>
          </div>
        </form>

        <aside className="panel form-note" aria-labelledby="after-heading">
          <h2 id="after-heading">After you create it</h2>
          <ul>
            <li>
              The invoice opens a case in <strong>open</strong>.
            </li>
            <li>
              If it is still unpaid after the due date, the case moves to{' '}
              <strong>past due</strong>.
            </li>
          </ul>
        </aside>
      </div>
    </div>
  );
}
