import { useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { Contact } from '../api';
import {
  contactKindLabel,
  formatLabel,
  formatPct,
  verificationLabel,
  verificationTone,
} from '../format';
import Badge from './Badge';

interface ContactsPanelProps {
  orgId: string;
  debtorId: string;
  contacts: Contact[];
  onChanged: () => void;
}

const KIND_OPTIONS = ['email', 'phone', 'address', 'social', 'postal'];

export default function ContactsPanel({
  orgId,
  debtorId,
  contacts,
  onChanged,
}: ContactsPanelProps) {
  const [open, setOpen] = useState(false);
  const [kind, setKind] = useState('email');
  const [value, setValue] = useState('');
  const [role, setRole] = useState('');
  const [valueError, setValueError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  async function handleAdd(e: FormEvent) {
    e.preventDefault();
    if (!value.trim()) {
      setValueError('Enter the contact value.');
      document.getElementById('contact-value')?.focus();
      return;
    }
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      await api.addContact(orgId, debtorId, {
        kind,
        value: value.trim(),
        role: role.trim(),
        source: 'manual',
      });
      setValue('');
      setRole('');
      setOpen(false);
      setStatus('Contact added.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="contacts-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="contacts-heading">
          Contacts
        </h2>
        {!open && (
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => {
              setOpen(true);
              setStatus(null);
            }}
          >
            Add contact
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

      {contacts.length === 0 ? (
        <p className="empty-inline">
          No contacts on file for this debtor. Add an email address so reminders have somewhere to
          go.
        </p>
      ) : (
        <ul className="record-list">
          {contacts.map((c) => (
            <li key={c.id} className="record-item">
              <div className="record-head">
                <span className="contact-value">{c.value}</span>
                {c.is_primary && <Badge tone="neutral">Primary</Badge>}
              </div>
              <p className="record-meta">
                <Badge tone={verificationTone(c.verification)}>
                  {verificationLabel(c.verification)}
                </Badge>
                <span>
                  {contactKindLabel(c.kind)}
                  {c.role ? ` · ${c.role}` : ''}
                </span>
              </p>
              <p className="record-meta">
                Source {formatLabel(c.source || 'unknown')}
                {c.confidence > 0 ? ` · ${formatPct(Math.round(c.confidence * 100))} confidence` : ''}
              </p>
            </li>
          ))}
        </ul>
      )}

      {open && (
        <form className="inline-form" onSubmit={handleAdd} noValidate>
          <h3 className="sub-heading">Add a contact</h3>
          <div className="field-row">
            <div className="field">
              <label htmlFor="contact-kind">Kind</label>
              <select
                id="contact-kind"
                name="kind"
                value={kind}
                onChange={(e) => setKind(e.target.value)}
                disabled={busy}
              >
                {KIND_OPTIONS.map((k) => (
                  <option key={k} value={k}>
                    {contactKindLabel(k)}
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor="contact-role">Role</label>
              <input
                id="contact-role"
                type="text"
                name="role"
                value={role}
                onChange={(e) => setRole(e.target.value)}
                disabled={busy}
                aria-describedby="contact-role-hint"
              />
              <p className="hint" id="contact-role-hint">
                Optional. For example, accounts payable.
              </p>
            </div>
          </div>
          <div className="field">
            <label htmlFor="contact-value">Contact value</label>
            <input
              id="contact-value"
              type="text"
              name="value"
              value={value}
              onChange={(e) => {
                setValue(e.target.value);
                if (valueError) setValueError(null);
              }}
              disabled={busy}
              aria-invalid={valueError ? true : undefined}
              aria-describedby={valueError ? 'contact-value-hint contact-value-error' : 'contact-value-hint'}
              required
            />
            {valueError && (
              <p className="field-error" id="contact-value-error" aria-live="polite">
                {valueError}
              </p>
            )}
            <p className="hint" id="contact-value-hint">
              An email address, phone number, or mailing address.
            </p>
          </div>
          <div className="inline-actions">
            <button type="submit" className="btn btn-secondary" disabled={busy}>
              {busy ? 'Saving…' : 'Save contact'}
            </button>
            <button
              type="button"
              className="btn btn-quiet"
              onClick={() => {
                setOpen(false);
                setValueError(null);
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
