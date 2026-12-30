import { useState } from 'react';
import { api, errorMessage } from '../api';
import type { Approval } from '../api';
import { approvalStateLabel, approvalTone, formatDate, formatLabel } from '../format';
import Badge from './Badge';

interface ApprovalsPanelProps {
  orgId: string;
  approvals: Approval[];
  onChanged: () => void;
}

export default function ApprovalsPanel({ orgId, approvals, onChanged }: ApprovalsPanelProps) {
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);

  const ordered = [...approvals].sort((a, b) => (a.created_at < b.created_at ? -1 : a.created_at > b.created_at ? 1 : 0));

  async function decide(approval: Approval, decision: 'approved' | 'refused') {
    setBusyId(approval.id);
    setError(null);
    setStatus(null);
    try {
      await api.decideApproval(orgId, approval.id, { state: decision, note: '' });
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
            return (
              <li key={a.id} className="record-item">
                <div className="record-head">
                  <span className="record-title">{formatLabel(a.kind)}</span>
                  <Badge tone={approvalTone(a.state)}>{approvalStateLabel(a.state)}</Badge>
                </div>
                {a.recommendation && <p className="record-body">{a.recommendation}</p>}
                <p className="record-meta">Raised {formatDate(a.created_at)}</p>
                {pending && (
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
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
