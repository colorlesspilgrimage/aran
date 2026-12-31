import { useState } from 'react';
import { api, errorMessage } from '../api';
import type { UnmatchedInboundRow } from '../api';
import { formatDate } from '../format';
import { useOrgResource } from '../hooks/useOrgResource';
import ResourceState, { ActionFeedback } from './ResourceState';

interface UnmatchedSectionProps {
  orgId: string;
}

export default function UnmatchedSection({ orgId }: UnmatchedSectionProps) {
  const resource = useOrgResource<UnmatchedInboundRow[]>(
    orgId,
    () => api.listUnmatchedInbound(orgId).then((res) => res.unmatched ?? []),
  );
  const rows = resource.data ?? [];
  const [busyId, setBusyId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  async function handleDismiss(id: string) {
    setBusyId(id);
    setActionError(null);
    try {
      await api.deleteUnmatchedInbound(orgId, id);
      resource.setData((prev) => (prev ?? []).filter((row) => row.id !== id));
    } catch (err) {
      setActionError(errorMessage(err));
    } finally {
      setBusyId(null);
    }
  }

  return (
    <section className="panel panel-pad settings-section" aria-labelledby="unmatched-heading">
      <h2 className="panel-title" id="unmatched-heading">
        Unmatched mail
      </h2>
      <p className="hint panel-hint">
        Replies that could not be matched to a case land here so nothing is lost. Read them and
        dismiss when handled.
      </p>

      <ResourceState
        loading={resource.loading}
        error={resource.error}
        onRetry={resource.reload}
        loadingLabel="Loading unmatched mail…"
      >
        <ActionFeedback error={actionError} />
        {rows.length === 0 ? (
          <p className="empty-inline">No unmatched mail. Replies that cannot be matched appear here.</p>
        ) : (
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>From</th>
                  <th>Subject</th>
                  <th>Received</th>
                  <th>Why unmatched</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr key={row.id}>
                    <td className="mono">{row.from_addr}</td>
                    <td>
                      {row.subject || '(no subject)'}
                      <span className="cell-sub">{row.body_text.slice(0, 120)}</span>
                    </td>
                    <td>{formatDate(row.received_at)}</td>
                    <td>{row.reason || '—'}</td>
                    <td>
                      <button
                        type="button"
                        className="btn btn-secondary btn-small"
                        onClick={() => handleDismiss(row.id)}
                        disabled={busyId === row.id}
                      >
                        {busyId === row.id ? 'Dismissing…' : 'Dismiss'}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </ResourceState>
    </section>
  );
}
