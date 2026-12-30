import { useState } from 'react';
import type { FormEvent } from 'react';
import { api, errorMessage } from '../api';
import type { CaseMessage, Contact } from '../api';
import {
  directionLabel,
  formatDatePart,
  formatTimePart,
  messageStatusLabel,
} from '../format';

interface ThreadPanelProps {
  orgId: string;
  caseId: string;
  messages: CaseMessage[];
  contacts: Contact[];
  onChanged: () => void;
}

interface FieldErrors {
  subject?: string;
  body?: string;
}

export default function ThreadPanel({
  orgId,
  caseId,
  messages,
  contacts,
  onChanged,
}: ThreadPanelProps) {
  const [composing, setComposing] = useState(false);
  const [subject, setSubject] = useState('');
  const [body, setBody] = useState('');
  const [contactId, setContactId] = useState('');
  const [errors, setErrors] = useState<FieldErrors>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const ordered = [...messages].sort((a, b) => (a.at < b.at ? -1 : a.at > b.at ? 1 : 0));
  const emailContacts = contacts.filter((c) => c.kind === 'email');

  async function handleSend(e: FormEvent) {
    e.preventDefault();
    const next: FieldErrors = {};
    if (!subject.trim()) next.subject = 'Enter a subject.';
    if (!body.trim()) next.body = 'Write the message text.';
    setErrors(next);
    if (next.subject) {
      document.getElementById('msg-subject')?.focus();
      return;
    }
    if (next.body) {
      document.getElementById('msg-body')?.focus();
      return;
    }
    setBusy(true);
    setError(null);
    setStatus(null);
    try {
      await api.sendMessage(orgId, caseId, {
        subject: subject.trim(),
        body: body.trim(),
        ...(contactId ? { contact_id: contactId } : {}),
      });
      setSubject('');
      setBody('');
      setContactId('');
      setComposing(false);
      setStatus('Message added to the thread.');
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="thread-heading">
      <div className="panel-head">
        <h2 className="panel-title" id="thread-heading">
          Thread
        </h2>
        {!composing && (
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => {
              setComposing(true);
              setStatus(null);
            }}
          >
            Write message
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

      {ordered.length === 0 ? (
        <p className="empty-inline">
          No messages yet. Nothing has been sent to or received from the debtor.
        </p>
      ) : (
        <ol className="thread">
          {ordered.map((m) => {
            const inbound = m.direction === 'inbound';
            return (
              <li
                key={m.id}
                className={`thread-item ${inbound ? 'thread-inbound' : 'thread-outbound'}`}
              >
                <p className="thread-head">
                  <span className="thread-direction">{directionLabel(m.direction)}</span>
                  <span className="tag">{messageStatusLabel(m.status)}</span>
                  <span className="thread-time">
                    {formatDatePart(m.at)}{' '}
                    <span className="thread-clock">{formatTimePart(m.at)}</span>
                  </span>
                </p>
                {m.subject && <p className="thread-subject">{m.subject}</p>}
                <p className="thread-body">{m.body_text}</p>
              </li>
            );
          })}
        </ol>
      )}

      {composing && (
        <form className="inline-form" onSubmit={handleSend} noValidate>
          <h3 className="sub-heading">New message</h3>
          <div className="field">
            <label htmlFor="msg-subject">Subject</label>
            <input
              id="msg-subject"
              type="text"
              name="subject"
              value={subject}
              onChange={(e) => {
                setSubject(e.target.value);
                if (errors.subject) setErrors((prev) => ({ ...prev, subject: undefined }));
              }}
              disabled={busy}
              aria-invalid={errors.subject ? true : undefined}
              aria-describedby={errors.subject ? 'msg-subject-error' : undefined}
              required
            />
            {errors.subject && (
              <p className="field-error" id="msg-subject-error" aria-live="polite">
                {errors.subject}
              </p>
            )}
          </div>
          <div className="field">
            <label htmlFor="msg-body">Message</label>
            <textarea
              id="msg-body"
              name="body"
              rows={4}
              value={body}
              onChange={(e) => {
                setBody(e.target.value);
                if (errors.body) setErrors((prev) => ({ ...prev, body: undefined }));
              }}
              disabled={busy}
              aria-invalid={errors.body ? true : undefined}
              aria-describedby={errors.body ? 'msg-body-error' : undefined}
              required
            />
            {errors.body && (
              <p className="field-error" id="msg-body-error" aria-live="polite">
                {errors.body}
              </p>
            )}
          </div>
          {emailContacts.length > 0 && (
            <div className="field">
              <label htmlFor="msg-contact">Send to</label>
              <select
                id="msg-contact"
                name="contact_id"
                value={contactId}
                onChange={(e) => setContactId(e.target.value)}
                disabled={busy}
              >
                <option value="">Primary contact</option>
                {emailContacts.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.value}
                    {c.is_primary ? ' (primary)' : ''}
                  </option>
                ))}
              </select>
            </div>
          )}
          <div className="inline-actions">
            <button type="submit" className="btn btn-secondary" disabled={busy}>
              {busy ? 'Sending…' : 'Send message'}
            </button>
            <button
              type="button"
              className="btn btn-quiet"
              onClick={() => {
                setComposing(false);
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
