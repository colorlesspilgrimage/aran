import { useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, api, errorMessage } from '../api';
import type { Invoice, Payment, PaymentLink } from '../api';
import { formatDate, formatMoney, paymentMethodLabel, todayDate } from '../format';

interface PaymentsPanelProps {
  orgId: string;
  caseId: string;
  invoice: Invoice;
  payments: Payment[];
  onChanged: () => void;
}

interface FieldErrors {
  amount?: string;
  date?: string;
  method?: string;
}

const METHOD_OPTIONS: { value: string; label: string }[] = [
  { value: 'bank_transfer', label: 'Bank transfer' },
  { value: 'card', label: 'Card' },
  { value: 'check', label: 'Check' },
  { value: 'cash', label: 'Cash' },
  { value: 'other', label: 'Other' },
];

export default function PaymentsPanel({
  orgId,
  caseId,
  invoice,
  payments,
  onChanged,
}: PaymentsPanelProps) {
  const [open, setOpen] = useState(false);
  const [amount, setAmount] = useState('');
  const [date, setDate] = useState(todayDate);
  const [method, setMethod] = useState('bank_transfer');
  const [reference, setReference] = useState('');
  const [errors, setErrors] = useState<FieldErrors>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const [link, setLink] = useState<PaymentLink | null>(null);
  const [linkBusy, setLinkBusy] = useState(false);
  const [linkError, setLinkError] = useState<string | null>(null);
  const [linkCopyStatus, setLinkCopyStatus] = useState<string | null>(null);

  const currency = invoice.currency || 'USD';
  const outstanding = Math.max(0, invoice.amount_cents - invoice.paid_cents);
  const ordered = [...payments].sort((a, b) => (a.paid_at < b.paid_at ? 1 : a.paid_at > b.paid_at ? -1 : 0));

  async function handleCreatePaymentLink() {
    setLinkError(null);
    setLinkCopyStatus(null);
    if (outstanding <= 0) {
      setLinkError('This invoice has no outstanding balance.');
      return;
    }
    setLinkBusy(true);
    try {
      const res = await api.createPaymentLink(orgId, caseId, { amount_cents: outstanding });
      setLink(res.link);
    } catch (err) {
      if (err instanceof ApiError && err.code === 'stripe_not_configured') {
        setLinkError(
          'Stripe is not configured. Add your Stripe keys in Settings under Payments (Stripe).',
        );
      } else {
        setLinkError(errorMessage(err));
      }
    } finally {
      setLinkBusy(false);
    }
  }

  async function handleCopyLink() {
    if (!link) return;
    try {
      await navigator.clipboard.writeText(link.url);
      setLinkCopyStatus('Link copied.');
    } catch {
      setLinkCopyStatus('Could not copy the link. Select it and copy it manually.');
    }
  }

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const next: FieldErrors = {};
    const parsed = Number(amount);
    if (!amount.trim() || !Number.isFinite(parsed) || parsed <= 0) {
      next.amount = 'Enter an amount greater than zero.';
    }
    if (!date) {
      next.date = 'Enter the payment date.';
    }
    if (!method) {
      next.method = 'Choose a payment method.';
    }
    setErrors(next);
    if (next.amount) {
      document.getElementById('pay-amount')?.focus();
      return;
    }
    if (next.date) {
      document.getElementById('pay-date')?.focus();
      return;
    }
    if (next.method) {
      document.getElementById('pay-method')?.focus();
      return;
    }
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      const cents = Math.round(parsed * 100);
      await api.recordPayment(orgId, caseId, {
        amount_cents: cents,
        paid_at: `${date}T00:00:00Z`,
        method,
        reference: reference.trim(),
      });
      setAmount('');
      setReference('');
      setOpen(false);
      setStatus(`Payment of ${formatMoney(cents, currency)} recorded.`);
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="payments-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="payments-heading">
          Payments
        </h2>
        <div className="panel-actions">
          <button
            type="button"
            className="btn btn-secondary"
            onClick={handleCreatePaymentLink}
            disabled={linkBusy || busy || outstanding <= 0}
            title={outstanding <= 0 ? 'Nothing is outstanding on this invoice.' : undefined}
          >
            {linkBusy ? 'Creating link…' : 'Create payment link'}
          </button>
          {!open && (
            <button
              type="button"
              className="btn btn-primary"
              onClick={() => {
                setOpen(true);
                setStatus(null);
              }}
            >
              Record payment
            </button>
          )}
        </div>
      </div>

      {error && (
        <div className="alert" role="alert">
          <p>{error}</p>
        </div>
      )}
      {linkError && (
        <div className="alert" role="alert">
          <p>{linkError}</p>
        </div>
      )}
      {status && (
        <p className="form-status" role="status">
          {status}
        </p>
      )}
      {link && (
        <div className="payment-link-result">
          <h3 className="sub-heading">Payment link</h3>
          <p className="hint">
            {formatMoney(link.amount_cents, currency)}. Share this link with the debtor to collect
            payment.
          </p>
          <div className="payment-link-row">
            <a
              className="doc-link mono payment-url"
              href={link.url}
              target="_blank"
              rel="noreferrer"
            >
              {link.url}
            </a>
            <button
              type="button"
              className="btn btn-secondary btn-small"
              onClick={handleCopyLink}
            >
              Copy link
            </button>
          </div>
          {linkCopyStatus && (
            <p className="form-status" role="status">
              {linkCopyStatus}
            </p>
          )}
        </div>
      )}

      {ordered.length === 0 ? (
        <p className="empty-inline">
          No payments recorded yet. Record one when money reaches the account.
        </p>
      ) : (
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>Paid on</th>
                <th className="num">Amount</th>
                <th>Method</th>
                <th>Reference</th>
              </tr>
            </thead>
            <tbody>
              {ordered.map((p) => (
                <tr key={p.id}>
                  <td>{formatDate(p.paid_at)}</td>
                  <td className="num">{formatMoney(p.amount_cents, currency)}</td>
                  <td>{paymentMethodLabel(p.method)}</td>
                  <td>
                    {p.reference ? p.reference : <span className="muted">None</span>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {open && (
        <form className="inline-form" onSubmit={handleSubmit} noValidate>
          <h3 className="sub-heading">Record a payment</h3>
          <div className="field-row">
            <div className="field">
              <label htmlFor="pay-amount">Amount</label>
              <input
                id="pay-amount"
                type="number"
                name="amount"
                min="0"
                step="0.01"
                inputMode="decimal"
                value={amount}
                onChange={(e) => {
                  setAmount(e.target.value);
                  if (errors.amount) setErrors((prev) => ({ ...prev, amount: undefined }));
                }}
                disabled={busy}
                aria-invalid={errors.amount ? true : undefined}
                aria-describedby={errors.amount ? 'pay-amount-hint pay-amount-error' : 'pay-amount-hint'}
                required
              />
              {errors.amount && (
                <p className="field-error" id="pay-amount-error" aria-live="polite">
                  {errors.amount}
                </p>
              )}
              <p className="hint" id="pay-amount-hint">
                In dollars, for example 1250.00.
              </p>
            </div>
            <div className="field">
              <label htmlFor="pay-date">Paid on</label>
              <input
                id="pay-date"
                type="date"
                name="paid_at"
                value={date}
                onChange={(e) => {
                  setDate(e.target.value);
                  if (errors.date) setErrors((prev) => ({ ...prev, date: undefined }));
                }}
                disabled={busy}
                aria-invalid={errors.date ? true : undefined}
                aria-describedby={errors.date ? 'pay-date-error' : undefined}
                required
              />
              {errors.date && (
                <p className="field-error" id="pay-date-error" aria-live="polite">
                  {errors.date}
                </p>
              )}
            </div>
          </div>
          <div className="field-row">
            <div className="field">
              <label htmlFor="pay-method">Method</label>
              <select
                id="pay-method"
                name="method"
                value={method}
                onChange={(e) => {
                  setMethod(e.target.value);
                  if (errors.method) setErrors((prev) => ({ ...prev, method: undefined }));
                }}
                disabled={busy}
                aria-invalid={errors.method ? true : undefined}
                aria-describedby={errors.method ? 'pay-method-error' : undefined}
              >
                {METHOD_OPTIONS.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {opt.label}
                  </option>
                ))}
              </select>
              {errors.method && (
                <p className="field-error" id="pay-method-error" aria-live="polite">
                  {errors.method}
                </p>
              )}
            </div>
            <div className="field">
              <label htmlFor="pay-reference">Reference</label>
              <input
                id="pay-reference"
                type="text"
                name="reference"
                value={reference}
                onChange={(e) => setReference(e.target.value)}
                disabled={busy}
                aria-describedby="pay-reference-hint"
              />
              <p className="hint" id="pay-reference-hint">
                Optional. A check number or transaction id.
              </p>
            </div>
          </div>
          <div className="inline-actions">
            <button type="submit" className="btn btn-primary" disabled={busy}>
              {busy ? 'Recording…' : 'Save payment'}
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
