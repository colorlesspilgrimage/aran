import { useEffect, useState } from 'react';
import { api, errorMessage } from '../api';
import type { CaseDetailResponse } from '../api';
import { formatDate, formatLabel, formatMoney } from '../format';

interface CaseDetailProps {
  orgId: string;
  caseId: string;
  onBack: () => void;
}

export default function CaseDetail({ orgId, caseId, onBack }: CaseDetailProps) {
  const [data, setData] = useState<CaseDetailResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    setData(null);
    api
      .getCase(orgId, caseId)
      .then((res) => {
        if (!cancelled) setData(res);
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
  }, [orgId, caseId]);

  return (
    <main className="page">
      <div className="page-head">
        <div>
          <button type="button" className="link" onClick={onBack}>
            ← Back to cases
          </button>
          <h1>Case {caseId}</h1>
        </div>
      </div>

      {loading && (
        <p className="muted" role="status">
          Loading case…
        </p>
      )}

      {error && (
        <p role="alert" className="error">
          {error}
        </p>
      )}

      {data && (
        <>
          <section className="card">
            <h2>Invoice</h2>
            <dl className="details">
              <div>
                <dt>Number</dt>
                <dd className="mono">{data.invoice.number}</dd>
              </div>
              <div>
                <dt>Status</dt>
                <dd>{formatLabel(data.invoice.status)}</dd>
              </div>
              <div>
                <dt>Amount</dt>
                <dd>{formatMoney(data.invoice.amount_cents, data.invoice.currency)}</dd>
              </div>
              <div>
                <dt>Paid</dt>
                <dd>{formatMoney(data.invoice.paid_cents, data.invoice.currency)}</dd>
              </div>
              <div>
                <dt>Outstanding</dt>
                <dd>
                  {formatMoney(
                    Math.max(0, data.invoice.amount_cents - data.invoice.paid_cents),
                    data.invoice.currency,
                  )}
                </dd>
              </div>
              <div>
                <dt>Due date</dt>
                <dd>{formatDate(data.invoice.due_date)}</dd>
              </div>
            </dl>
          </section>

          <section className="card">
            <h2>Case</h2>
            <dl className="details">
              <div>
                <dt>State</dt>
                <dd>
                  <span className={`badge state-${data.case.state}`}>
                    {formatLabel(data.case.state)}
                  </span>
                </dd>
              </div>
              <div>
                <dt>Rung</dt>
                <dd>{data.case.rung}</dd>
              </div>
              <div>
                <dt>Autonomy</dt>
                <dd>{formatLabel(data.case.autonomy)}</dd>
              </div>
              <div>
                <dt>Next action</dt>
                <dd>{formatDate(data.case.next_action_at)}</dd>
              </div>
              <div>
                <dt>Opened</dt>
                <dd>{formatDate(data.case.opened_at)}</dd>
              </div>
            </dl>
          </section>

          <section className="card">
            <h2>Timeline</h2>
            {data.transitions.length === 0 ? (
              <p className="muted">No transitions recorded yet.</p>
            ) : (
              <ol className="timeline">
                {data.transitions.map((t) => (
                  <li key={t.id}>
                    <div className="timeline-head">
                      <span className="timeline-states">
                        {t.from_state ? formatLabel(t.from_state) : '—'} →{' '}
                        {formatLabel(t.to_state)}
                      </span>
                      <span className="muted">{formatDate(t.at)}</span>
                    </div>
                    <div className="timeline-meta">
                      <span className="badge">{t.event}</span>
                      <span className="muted">by {t.actor}</span>
                    </div>
                    {t.reason && <p className="timeline-reason">{t.reason}</p>}
                  </li>
                ))}
              </ol>
            )}
          </section>
        </>
      )}
    </main>
  );
}
