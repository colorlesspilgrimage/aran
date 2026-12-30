import { useEffect, useState } from 'react';
import { api, errorMessage } from '../api';
import type { CaseDetailResponse } from '../api';
import { formatDate, formatDatePart, formatLabel, formatMoney, formatTimePart } from '../format';
import StateBadge from '../components/StateBadge';

interface CaseDetailProps {
  orgId: string;
  caseId: string;
  onBack: () => void;
}

export default function CaseDetail({ orgId, caseId, onBack }: CaseDetailProps) {
  const [data, setData] = useState<CaseDetailResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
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
  }, [orgId, caseId, reloadKey]);

  const outstanding = data
    ? Math.max(0, data.invoice.amount_cents - data.invoice.paid_cents)
    : 0;

  return (
    <div className="page">
      <button type="button" className="back-link" onClick={onBack}>
        Back to cases
      </button>

      <div className="page-head">
        <div>
          <div className="title-row">
            <h1 className="page-title">
              {data ? `Invoice ${data.invoice.number}` : `Case ${caseId}`}
            </h1>
            {data && <StateBadge state={data.case.state} />}
          </div>
          <p className="page-sub">
            {data
              ? `Case ${caseId} · Opened ${formatDate(data.case.opened_at)}`
              : `Case ${caseId}`}
          </p>
        </div>
      </div>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading case…
          </span>
          <div aria-hidden="true">
            <div className="skeleton skeleton-title" />
            <div className="panel panel-pad">
              <div className="skeleton skeleton-block" />
              <div className="skeleton skeleton-block" />
            </div>
          </div>
        </div>
      )}

      {!loading && error && (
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
      )}

      {!loading && !error && data && (
        <>
          <section className="panel detail-hero" aria-label="Invoice summary">
            <div className="money-block">
              <span className="field-label">Outstanding</span>
              <span className="money-figure">
                {formatMoney(outstanding, data.invoice.currency)}
              </span>
            </div>
            <dl className="figure-list">
              <div>
                <dt>Invoice total</dt>
                <dd className="num">
                  {formatMoney(data.invoice.amount_cents, data.invoice.currency)}
                </dd>
              </div>
              <div>
                <dt>Paid</dt>
                <dd className="num">{formatMoney(data.invoice.paid_cents, data.invoice.currency)}</dd>
              </div>
              <div>
                <dt>Due date</dt>
                <dd>{formatDate(data.invoice.due_date)}</dd>
              </div>
              <div>
                <dt>Invoice status</dt>
                <dd>{formatLabel(data.invoice.status)}</dd>
              </div>
            </dl>
          </section>

          <div className="detail-grid">
            <section className="panel panel-pad" aria-labelledby="timeline-heading">
              <h2 className="panel-title" id="timeline-heading">
                Timeline
              </h2>
              {data.transitions.length === 0 ? (
                <p className="empty-inline">
                  No transitions recorded yet. The case is still in its first state.
                </p>
              ) : (
                <ol className="timeline">
                  {data.transitions.map((t) => (
                    <li className="timeline-item" key={t.id}>
                      <div className="timeline-time">
                        <span className="timeline-date">{formatDatePart(t.at)}</span>
                        <span className="timeline-clock">{formatTimePart(t.at)}</span>
                      </div>
                      <div>
                        <p className="timeline-change">
                          {t.from_state ? formatLabel(t.from_state) : 'New case'}{' '}
                          <span className="timeline-arrow">→</span>{' '}
                          <strong>{formatLabel(t.to_state)}</strong>
                        </p>
                        <p className="timeline-meta">
                          <span className="tag">{formatLabel(t.event)}</span>
                          <span>by {t.actor}</span>
                        </p>
                        {t.reason && <p className="timeline-reason">{t.reason}</p>}
                      </div>
                    </li>
                  ))}
                </ol>
              )}
            </section>

            <aside className="panel panel-pad" aria-labelledby="case-heading">
              <h2 className="panel-title" id="case-heading">
                Case details
              </h2>
              <dl className="facts">
                <div>
                  <dt>Next action due</dt>
                  <dd>
                    {data.case.next_action_at
                      ? formatDate(data.case.next_action_at)
                      : 'None scheduled'}
                  </dd>
                </div>
                <div>
                  <dt>Rung</dt>
                  <dd className="num">{data.case.rung}</dd>
                </div>
                <div>
                  <dt>Autonomy</dt>
                  <dd>{formatLabel(data.case.autonomy)}</dd>
                </div>
                <div>
                  <dt>Debtor</dt>
                  <dd className="mono">{data.case.debtor_id}</dd>
                </div>
              </dl>
            </aside>
          </div>
        </>
      )}
    </div>
  );
}
