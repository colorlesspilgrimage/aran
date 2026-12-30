import { useState } from 'react';
import { api, errorMessage } from '../api';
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
                        disabled={busyId !== null}
                      >
                        {busyId === a.id ? 'Saving…' : 'Approve'}
                      </button>
                      <button
                        type="button"
                        className="btn btn-quiet"
                        onClick={() => decide(a, 'refused')}
                        disabled={busyId !== null}
                      >
                        Refuse
                      </button>
                    </div>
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
