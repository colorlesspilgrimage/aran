import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Debtor } from '../api';

interface NewInvoiceProps {
  orgId: string;
  onCreated: (caseId: string) => void;
  onCancel: () => void;
}

function today(): string {
  return new Date().toISOString().slice(0, 10);
}

export default function NewInvoice({ orgId, onCreated, onCancel }: NewInvoiceProps) {
  const [debtors, setDebtors] = useState<Debtor[]>([]);
  const [debtorsLoading, setDebtorsLoading] = useState(true);
  const [debtorsError, setDebtorsError] = useState<string | null>(null);

  const [number, setNumber] = useState('');
  const [debtorId, setDebtorId] = useState('');
  const [amount, setAmount] = useState('');
  const [currency, setCurrency] = useState('USD');
  const [issueDate, setIssueDate] = useState(today());
  const [dueDate, setDueDate] = useState('');
  const [description, setDescription] = useState('');

  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [showNewDebtor, setShowNewDebtor] = useState(false);
  const [newDebtorKind, setNewDebtorKind] = useState('business');
  const [newDebtorName, setNewDebtorName] = useState('');
  const [newDebtorLegalName, setNewDebtorLegalName] = useState('');
  const [debtorBusy, setDebtorBusy] = useState(false);
  const [debtorError, setDebtorError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    api
      .listDebtors(orgId)
      .then((res) => {
        if (!cancelled) setDebtors(res.debtors);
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
  }, [orgId]);

  async function handleCreateDebtor(e: FormEvent) {
    e.preventDefault();
    if (!newDebtorName.trim()) {
      setDebtorError('Debtor name is required.');
      return;
    }
    setDebtorBusy(true);
    setDebtorError(null);
    try {
      const res = await api.createDebtor(orgId, {
        kind: newDebtorKind,
        name: newDebtorName.trim(),
        legal_name: newDebtorLegalName.trim(),
      });
      setDebtors((prev) => [...prev, res.debtor]);
      setDebtorId(res.debtor.id);
      setShowNewDebtor(false);
      setNewDebtorName('');
      setNewDebtorLegalName('');
    } catch (err) {
      setDebtorError(errorMessage(err));
    } finally {
      setDebtorBusy(false);
    }
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!number.trim()) {
      setError('Invoice number is required.');
      return;
    }
    if (!debtorId) {
      setError('Select a debtor.');
      return;
    }
    const parsed = Number(amount);
    if (!Number.isFinite(parsed) || parsed <= 0) {
      setError('Enter an amount greater than zero.');
      return;
    }
    if (!issueDate || !dueDate) {
      setError('Issue date and due date are required.');
      return;
    }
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
    <main className="page">
      <div className="page-head">
        <div>
          <button type="button" className="link" onClick={onCancel}>
            ← Back to cases
          </button>
          <h1>New invoice</h1>
        </div>
      </div>

      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}

      <form className="card form" onSubmit={handleSubmit}>
        <label className="field">
          <span>Invoice number</span>
          <input
            type="text"
            name="number"
            value={number}
            onChange={(e) => setNumber(e.target.value)}
            disabled={busy}
            required
          />
        </label>

        <div className="field">
          <span>Debtor</span>
          {debtorsError && <p className="error">{debtorsError}</p>}
          {debtorsLoading ? (
            <p className="muted">Loading debtors…</p>
          ) : debtors.length === 0 && !showNewDebtor ? (
            <p className="muted">No debtors yet — add one to attach this invoice.</p>
          ) : (
            !showNewDebtor && (
              <select
                name="debtor_id"
                aria-label="Debtor"
                value={debtorId}
                onChange={(e) => setDebtorId(e.target.value)}
                disabled={busy}
                required
              >
                <option value="">Select a debtor…</option>
                {debtors.map((d) => (
                  <option key={d.id} value={d.id}>
                    {d.name} ({d.kind})
                  </option>
                ))}
              </select>
            )
          )}
          {!showNewDebtor && (
            <button
              type="button"
              className="link"
              onClick={() => setShowNewDebtor(true)}
              disabled={debtorsLoading}
            >
              + New debtor
            </button>
          )}
          {showNewDebtor && (
            <div className="subform">
              <h3>New debtor</h3>
              {debtorError && (
                <p role="alert" className="error">
                  {debtorError}
                </p>
              )}
              <label className="field">
                <span>Kind</span>
                <select
                  value={newDebtorKind}
                  onChange={(e) => setNewDebtorKind(e.target.value)}
                  disabled={debtorBusy}
                >
                  <option value="business">Business</option>
                  <option value="consumer">Consumer</option>
                </select>
              </label>
              <label className="field">
                <span>Name</span>
                <input
                  type="text"
                  value={newDebtorName}
                  onChange={(e) => setNewDebtorName(e.target.value)}
                  disabled={debtorBusy}
                />
              </label>
              <label className="field">
                <span>Legal name</span>
                <input
                  type="text"
                  value={newDebtorLegalName}
                  onChange={(e) => setNewDebtorLegalName(e.target.value)}
                  disabled={debtorBusy}
                />
              </label>
              <div className="actions">
                <button
                  type="button"
                  className="primary"
                  onClick={handleCreateDebtor}
                  disabled={debtorBusy}
                >
                  {debtorBusy ? 'Saving…' : 'Save debtor'}
                </button>
                <button
                  type="button"
                  className="link"
                  onClick={() => {
                    setShowNewDebtor(false);
                    setDebtorError(null);
                  }}
                  disabled={debtorBusy}
                >
                  Cancel
                </button>
              </div>
            </div>
          )}
        </div>

        <div className="field-row">
          <label className="field">
            <span>Amount</span>
            <input
              type="number"
              name="amount"
              min="0"
              step="0.01"
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              disabled={busy}
              required
            />
          </label>
          <label className="field narrow">
            <span>Currency</span>
            <input
              type="text"
              name="currency"
              value={currency}
              onChange={(e) => setCurrency(e.target.value)}
              disabled={busy}
              required
            />
          </label>
        </div>

        <div className="field-row">
          <label className="field">
            <span>Issue date</span>
            <input
              type="date"
              name="issue_date"
              value={issueDate}
              onChange={(e) => setIssueDate(e.target.value)}
              disabled={busy}
              required
            />
          </label>
          <label className="field">
            <span>Due date</span>
            <input
              type="date"
              name="due_date"
              value={dueDate}
              onChange={(e) => setDueDate(e.target.value)}
              disabled={busy}
              required
            />
          </label>
        </div>

        <label className="field">
          <span>Description</span>
          <textarea
            name="description"
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            disabled={busy}
          />
        </label>

        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {busy ? 'Creating…' : 'Create invoice'}
          </button>
          <button type="button" className="link" onClick={onCancel} disabled={busy}>
            Cancel
          </button>
        </div>
      </form>
    </main>
  );
}
