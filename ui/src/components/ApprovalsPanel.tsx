import { useState } from 'react';
import type { FormEvent } from 'react';
import { ApiError, api, errorMessage } from '../api';
import type { Approval } from '../api';
import { approvalStateLabel, approvalTone, formatDate, formatLabel } from '../format';
import Badge from './Badge';
import ApprovalPayload from './ApprovalPayload';

interface ApprovalsPanelProps {
  orgId: string;
  approvals: Approval[];
  currency?: string;
  onChanged: () => void;
}

function approvalWhy(kind: string): string {
  switch (kind) {
    case 'settlement_outside_mandate':
      return 'This settlement goes beyond the mandate for the case, so a person has to approve it.';
    case 'legal_doc_send':
      return 'A legal document is ready to go to the debtor and needs a person to approve it.';
    case 'non_debtor_contact':
      return 'The agent wants to contact someone other than the debtor.';
    case 'write_off':
      return 'Writing off the remaining balance needs a person to approve it.';
    case 'low_confidence_first_contact':
      return 'The first contact detail was found with low confidence, so a person should confirm it.';
    case 'amount_over_threshold':
      return 'The amount is over the limit the playbook allows the agent to handle alone.';
    case 'budget_overrun':
      return 'The agent has reached its spending budget and needs a person to continue.';
    case 'send_message':
      return 'The agent drafted a message that needs a person to approve before it is sent.';
    case 'close_case':
      return 'Closing the case needs a person to approve it.';
    case 'agent_request':
      return 'The agent asked for a decision before taking the next step.';
    case 'firewall_block':
      return 'A contact rule blocked an action, so a person needs to review it.';
    default:
      return `The agent needs a person to decide on ${formatLabel(kind)}.`;
  }
}

function notifyErrorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.code === 'mail_unavailable') {
      return 'Mail is not available. Connect a mailbox in Settings to email approval links.';
    }
    if (err.code === 'approval_links_unavailable') {
      return 'Approval links are not available. Check the reply domain in Settings.';
    }
  }
  return errorMessage(err);
}

export default function ApprovalsPanel({
  orgId,
  approvals,
  currency = 'USD',
  onChanged,
}: ApprovalsPanelProps) {
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [notes, setNotes] = useState<Record<string, string>>({});

  const [emailOpenId, setEmailOpenId] = useState<string | null>(null);
  const [emailById, setEmailById] = useState<Record<string, string>>({});
  const [emailBusyId, setEmailBusyId] = useState<string | null>(null);
  const [emailErrors, setEmailErrors] = useState<Record<string, string>>({});
  const [emailStatuses, setEmailStatuses] = useState<Record<string, string>>({});

  const ordered = [...approvals].sort((a, b) => (a.created_at < b.created_at ? -1 : a.created_at > b.created_at ? 1 : 0));

  async function decide(approval: Approval, decision: 'approved' | 'refused') {
    setBusyId(approval.id);
    setError(null);
    setStatus(null);
    try {
      const note = (notes[approval.id] ?? '').trim();
      await api.decideApproval(orgId, approval.id, { state: decision, note });
      setStatus(`Approval ${decision === 'approved' ? 'approved' : 'refused'}.`);
      onChanged();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusyId(null);
    }
  }

  async function handleSendEmail(e: FormEvent, approval: Approval) {
    e.preventDefault();
    const id = approval.id;
    const trimmed = (emailById[id] ?? '').trim();
    if (!trimmed) {
      setEmailErrors((prev) => ({ ...prev, [id]: 'Enter an email address.' }));
      document.getElementById(`approval-email-${id}`)?.focus();
      return;
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmed)) {
      setEmailErrors((prev) => ({ ...prev, [id]: 'Enter a valid email address.' }));
      document.getElementById(`approval-email-${id}`)?.focus();
      return;
    }
    setEmailBusyId(id);
    setEmailErrors((prev) => ({ ...prev, [id]: '' }));
    setEmailStatuses((prev) => ({ ...prev, [id]: '' }));
    try {
      const res = await api.notifyApproval(orgId, id, trimmed);
      setEmailStatuses((prev) => ({
        ...prev,
        [id]: `Approval link sent to ${res.to || trimmed}.`,
      }));
      setEmailOpenId(null);
      setEmailById((prev) => ({ ...prev, [id]: '' }));
    } catch (err) {
      setEmailErrors((prev) => ({ ...prev, [id]: notifyErrorMessage(err) }));
    } finally {
      setEmailBusyId(null);
    }
  }

  return (
    <section className="panel panel-pad" aria-labelledby="approvals-heading">
      <h2 className="panel-title" id="approvals-heading">
        Approvals
      </h2>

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
          Nothing needs a decision. Approvals appear here when the agent asks before acting.
        </p>
      ) : (
        <ul className="record-list">
          {ordered.map((a) => {
            const pending = a.state === 'pending';
            const noteId = `approval-note-${a.id}`;
            return (
              <li key={a.id} className="record-item">
                <div className="record-head">
                  <span className="record-title">{formatLabel(a.kind)}</span>
                  <Badge tone={approvalTone(a.state)}>{approvalStateLabel(a.state)}</Badge>
                </div>
                <p className="approval-why">
                  <span className="approval-why-label">Why this needs you:</span> {approvalWhy(a.kind)}
                </p>
                {a.recommendation && <p className="record-body">{a.recommendation}</p>}
                <div className="approval-payload">
                  <ApprovalPayload payload={a.payload} currency={currency} />
                </div>
                <p className="record-meta">Raised {formatDate(a.created_at)}</p>
                {pending && (
                  <>
                    <div className="field approval-note">
                      <label htmlFor={noteId}>Note</label>
                      <input
                        id={noteId}
                        type="text"
                        value={notes[a.id] ?? ''}
                        onChange={(e) =>
                          setNotes((prev) => ({ ...prev, [a.id]: e.target.value }))
                        }
                        disabled={busyId !== null}
                        aria-describedby={`${noteId}-hint`}
                      />
                      <p className="hint" id={`${noteId}-hint`}>
                        Optional. Recorded with the decision.
                      </p>
                    </div>
                    <div className="approval-actions">
                      <button
                        type="button"
                        className="btn btn-secondary"
                        onClick={() => decide(a, 'approved')}
                        disabled={busyId !== null || emailBusyId !== null}
                      >
                        {busyId === a.id ? 'Saving…' : 'Approve'}
                      </button>
                      <button
                        type="button"
                        className="btn btn-quiet"
                        onClick={() => decide(a, 'refused')}
                        disabled={busyId !== null || emailBusyId !== null}
                      >
                        Refuse
                      </button>
                      <button
                        type="button"
                        className="btn btn-quiet"
                        aria-expanded={emailOpenId === a.id}
                        onClick={() => {
                          setEmailOpenId((prev) => (prev === a.id ? null : a.id));
                          setEmailErrors((prev) => ({ ...prev, [a.id]: '' }));
                          setEmailStatuses((prev) => ({ ...prev, [a.id]: '' }));
                        }}
                        disabled={busyId !== null || emailBusyId !== null}
                      >
                        Email approval link
                      </button>
                    </div>
                    {emailOpenId === a.id && (
                      <form
                        className="approval-email-form"
                        onSubmit={(e) => handleSendEmail(e, a)}
                        noValidate
                      >
                        <div className="field">
                          <label htmlFor={`approval-email-${a.id}`}>Email address</label>
                          <input
                            id={`approval-email-${a.id}`}
                            type="email"
                            autoComplete="email"
                            value={emailById[a.id] ?? ''}
                            onChange={(e) => {
                              setEmailById((prev) => ({ ...prev, [a.id]: e.target.value }));
                              if (emailErrors[a.id]) {
                                setEmailErrors((prev) => ({ ...prev, [a.id]: '' }));
                              }
                            }}
                            disabled={emailBusyId !== null}
                            aria-invalid={emailErrors[a.id] ? true : undefined}
                            aria-describedby={
                              emailErrors[a.id] ? `approval-email-${a.id}-error` : undefined
                            }
                          />
                          {emailErrors[a.id] && (
                            <p
                              className="field-error"
                              id={`approval-email-${a.id}-error`}
                              role="alert"
                            >
                              {emailErrors[a.id]}
                            </p>
                          )}
                        </div>
                        <div className="inline-actions">
                          <button
                            type="submit"
                            className="btn btn-secondary btn-small"
                            disabled={emailBusyId !== null}
                          >
                            {emailBusyId === a.id ? 'Sending…' : 'Send approval link'}
                          </button>
                          <button
                            type="button"
                            className="btn btn-quiet btn-small"
                            onClick={() => {
                              setEmailOpenId(null);
                              setEmailErrors((prev) => ({ ...prev, [a.id]: '' }));
                            }}
                            disabled={emailBusyId !== null}
                          >
                            Cancel
                          </button>
                        </div>
                      </form>
                    )}
                    {emailStatuses[a.id] && (
                      <p className="form-status" role="status">
                        {emailStatuses[a.id]}
                      </p>
                    )}
                  </>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
