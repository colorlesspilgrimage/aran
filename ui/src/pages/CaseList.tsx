import { useCallback, useEffect, useState } from 'react';
import { CASE_STATES, api, errorMessage } from '../api';
import type { CaseRow } from '../api';
import { formatDate, formatLabel } from '../format';

interface CaseListProps {
  orgId: string;
  onOpenCase: (caseId: string) => void;
  onNewInvoice: () => void;
}

export default function CaseList({ orgId, onOpenCase, onNewInvoice }: CaseListProps) {
  const [cases, setCases] = useState<CaseRow[]>([]);
  const [stateFilter, setStateFilter] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(
    (signal: { cancelled: boolean }) => {
      setLoading(true);
      setError(null);
      api
        .listCases(orgId, stateFilter || undefined)
        .then((res) => {
          if (!signal.cancelled) setCases(res.cases);
        })
        .catch((err: unknown) => {
          if (!signal.cancelled) setError(errorMessage(err));
        })
        .finally(() => {
          if (!signal.cancelled) setLoading(false);
        });
    },
    [orgId, stateFilter],
  );

  useEffect(() => {
    const signal = { cancelled: false };
    load(signal);
    return () => {
      signal.cancelled = true;
    };
  }, [load]);

  return (
    <main className="page">
      <div className="page-head">
        <h1>Cases</h1>
        <button type="button" className="primary" onClick={onNewInvoice}>
          New invoice
        </button>
      </div>

      <div className="toolbar">
        <label className="inline-field">
          <span>State</span>
          <select
            aria-label="Filter by state"
            value={stateFilter}
            onChange={(e) => setStateFilter(e.target.value)}
          >
            <option value="">All states</option>
            {CASE_STATES.map((state) => (
              <option key={state} value={state}>
                {formatLabel(state)}
              </option>
            ))}
          </select>
        </label>
      </div>

      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}

      {loading ? (
        <p className="muted" role="status">
          Loading cases…
        </p>
      ) : error ? null : cases.length === 0 ? (
        <div className="card empty">
          <p>{stateFilter ? `No cases in state "${formatLabel(stateFilter)}".` : 'No cases yet.'}</p>
          <p className="muted">Create an invoice to open a case and start tracking it.</p>
        </div>
      ) : (
        <div className="card">
          <table className="table">
            <thead>
              <tr>
                <th>Case</th>
                <th>State</th>
                <th>Invoice</th>
                <th>Debtor</th>
                <th>Rung</th>
                <th>Autonomy</th>
                <th>Next action</th>
                <th>Opened</th>
              </tr>
            </thead>
            <tbody>
              {cases.map((c) => (
                <tr key={c.id} onClick={() => onOpenCase(c.id)} className="clickable-row">
                  <td>
                    <button
                      type="button"
                      className="link"
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenCase(c.id);
                      }}
                    >
                      {c.id}
                    </button>
                  </td>
                  <td>
                    <span className={`badge state-${c.state}`}>{formatLabel(c.state)}</span>
                  </td>
                  <td className="mono">{c.invoice_id}</td>
                  <td className="mono">{c.debtor_id}</td>
                  <td>{c.rung}</td>
                  <td>{formatLabel(c.autonomy)}</td>
                  <td>{formatDate(c.next_action_at)}</td>
                  <td>{formatDate(c.opened_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </main>
  );
}
