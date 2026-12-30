import { useEffect, useState } from 'react';
import { CASE_STATES, api, errorMessage } from '../api';
import type { CaseRow } from '../api';
import { formatDate, formatLabel, formatMoney } from '../format';
import StateBadge from '../components/StateBadge';

interface CaseListProps {
  orgId: string;
  onOpenCase: (caseId: string) => void;
  onNewInvoice: () => void;
}

export default function CaseList({ orgId, onOpenCase, onNewInvoice }: CaseListProps) {
  const [cases, setCases] = useState<CaseRow[] | null>(null);
  const [stateFilter, setStateFilter] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    api
      .listCases(orgId, stateFilter || undefined)
      .then((res) => {
        if (!cancelled) setCases(res.cases);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [orgId, stateFilter, reloadKey]);

  const loadedCount = cases?.length ?? 0;
  const showNewInvoice = !loading && !error && loadedCount > 0;
  const showFilter = !loading && !error;

  let sub = '';
  if (loading) {
    sub = 'Loading cases';
  } else if (!error && cases) {
    sub = `${loadedCount} ${loadedCount === 1 ? 'case' : 'cases'}`;
    if (stateFilter) sub += ` in ${formatLabel(stateFilter)}`;
  }

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Cases</h1>
          {sub && <p className="page-sub">{sub}</p>}
        </div>
        {showNewInvoice && (
          <button type="button" className="btn btn-primary" onClick={onNewInvoice}>
            New invoice
          </button>
        )}
      </div>

      {showFilter && (
        <div className="toolbar">
          <label className="filter" htmlFor="state-filter">
            <span>State</span>
            <select
              id="state-filter"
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
      )}

      {loading ? (
        <div className="panel" aria-busy="true">
          <span className="sr-only" role="status">
            Loading cases…
          </span>
          <div className="skeleton-list" aria-hidden="true">
            {[0, 1, 2, 3, 4].map((row) => (
              <div className="skeleton-row" key={row}>
                <span className="skeleton" />
                <span className="skeleton" />
                <span className="skeleton" />
                <span className="skeleton" />
                <span className="skeleton" />
              </div>
            ))}
          </div>
        </div>
      ) : error ? (
        <div className="alert" role="alert">
          <p>{error}</p>
          <button
            type="button"
            className="btn btn-secondary"
            onClick={() => setReloadKey((key) => key + 1)}
          >
            Try again
          </button>
        </div>
      ) : cases && cases.length === 0 ? (
        stateFilter ? (
          <div className="panel empty-state">
            <h2>No cases in {formatLabel(stateFilter)}</h2>
            <p>There are no cases in this state right now.</p>
            <button type="button" className="btn btn-secondary" onClick={() => setStateFilter('')}>
              Show all cases
            </button>
          </div>
        ) : (
          <div className="panel empty-state">
            <h2>No cases yet</h2>
            <p>
              Create an invoice to open your first case. It starts in open and moves to past due
              if it isn&apos;t paid by the due date.
            </p>
            <button type="button" className="btn btn-primary" onClick={onNewInvoice}>
              New invoice
            </button>
          </div>
        )
      ) : cases ? (
        <div className="panel">
          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>Invoice</th>
                  <th>State</th>
                  <th>Debtor</th>
                  <th className="num">Balance</th>
                  <th>Due</th>
                  <th className="num">Rung</th>
                  <th>Autonomy</th>
                  <th>Next action due</th>
                </tr>
              </thead>
              <tbody>
                {cases.map((c) => (
                  <tr key={c.id}>
                    <td>
                      <button type="button" className="link-btn mono" onClick={() => onOpenCase(c.id)}>
                        {c.invoice_number || c.invoice_id}
                      </button>
                      <span className="cell-sub">Opened {formatDate(c.opened_at)}</span>
                    </td>
                    <td>
                      <StateBadge state={c.state} />
                    </td>
                    <td>
                      {c.debtor_name || <span className="mono">{c.debtor_id}</span>}
                    </td>
                    <td className="num">
                      {typeof c.outstanding_cents === 'number'
                        ? formatMoney(c.outstanding_cents, c.currency || 'USD')
                        : '—'}
                    </td>
                    <td>{c.due_date ? formatDate(c.due_date) : '—'}</td>
                    <td className="num">{c.rung}</td>
                    <td>{formatLabel(c.autonomy)}</td>
                    <td>
                      {c.next_action_at ? (
                        formatDate(c.next_action_at)
                      ) : (
                        <span className="muted">None scheduled</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}
    </div>
  );
}
