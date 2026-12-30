import { useEffect, useState } from 'react';
import { api, errorMessage } from '../api';
import type { UnmatchedInboundRow } from '../api';
import { formatDate } from '../format';

interface UnmatchedSectionProps {
  orgId: string;
}

export default function UnmatchedSection({ orgId }: UnmatchedSectionProps) {
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const [rows, setRows] = useState<UnmatchedInboundRow[]>([]);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    api
      .listUnmatchedInbound(orgId)
      .then((res) => {
        if (!cancelled) setRows(res.unmatched ?? []);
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
  }, [orgId, reloadKey]);

  async function handleDismiss(id: string) {
    setBusyId(id);
    setActionError(null);
    try {
      await api.deleteUnmatchedInbound(orgId, id);
      setRows((prev) => prev.filter((row) => row.id !== id));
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

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading unmatched mail…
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
          {actionError && (
            <div className="alert" role="alert">
              <p>{actionError}</p>
            </div>
          )}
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
        </>
      )}
    </section>
  );
}
