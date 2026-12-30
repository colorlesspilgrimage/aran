import { useEffect, useState } from 'react';
import { api, errorMessage } from '../api';
import type { AgingBucket, CaseRow, Metrics } from '../api';
import {
  engineReportSummary,
  formatDate,
  formatMoney,
  formatPct,
} from '../format';
import StateBadge from '../components/StateBadge';

interface DashboardProps {
  orgId: string;
  onOpenCase: (caseId: string) => void;
  onNewInvoice: () => void;
  onViewCases: () => void;
}

const RECENT_LIMIT = 6;

function bucketRange(bucket: AgingBucket): string {
  if (bucket.max_days <= 0) return 'Not yet due';
  if (bucket.max_days >= 999) return `${bucket.min_days}+ days`;
  return `${bucket.min_days}–${bucket.max_days} days`;
}

function bucketLabel(bucket: AgingBucket): string {
  return bucket.label || bucketRange(bucket);
}

function showsRangeHint(bucket: AgingBucket): boolean {
  return Boolean(bucket.label) && !/day/i.test(bucket.label);
}

function Kpi({ label, value, hint }: { label: string; value: string; hint: string }) {
  return (
    <div className="panel kpi">
      <dt className="kpi-label">{label}</dt>
      <dd className="kpi-value num">{value}</dd>
      <dd className="kpi-hint">{hint}</dd>
    </div>
  );
}

function KpiRow({ metrics }: { metrics: Metrics }) {
  return (
    <dl className="kpi-row">
      <Kpi
        label="Outstanding"
        value={formatMoney(metrics.outstanding_cents, 'USD')}
        hint={`${metrics.invoices_open} open of ${metrics.invoices_total} invoices`}
      />
      <Kpi
        label="Overdue"
        value={formatMoney(metrics.overdue_cents, 'USD')}
        hint="Past the due date"
      />
      <Kpi
        label="Recovered"
        value={formatMoney(metrics.recovered_cents, 'USD')}
        hint="Collected from debtors"
      />
      <Kpi
        label="Paid on time"
        value={formatPct(metrics.paid_on_time_pct)}
        hint={`${metrics.invoices_paid_on_time} on time · ${metrics.invoices_paid_late} late`}
      />
      <Kpi
        label="Open cases"
        value={String(metrics.invoices_open)}
        hint="Still being collected"
      />
      <Kpi
        label="Pending approvals"
        value={String(metrics.approvals_pending)}
        hint="Waiting for a decision"
      />
    </dl>
  );
}

export default function Dashboard({
  orgId,
  onOpenCase,
  onNewInvoice,
  onViewCases,
}: DashboardProps) {
  const [metrics, setMetrics] = useState<Metrics | null>(null);
  const [aging, setAging] = useState<AgingBucket[]>([]);
  const [cases, setCases] = useState<CaseRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const [tickBusy, setTickBusy] = useState(false);
  const [tickError, setTickError] = useState<string | null>(null);
  const [tickStatus, setTickStatus] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    Promise.all([api.getMetrics(orgId), api.listCases(orgId)])
      .then(([metricsRes, casesRes]) => {
        if (cancelled) return;
        setMetrics(metricsRes.metrics);
        setAging(metricsRes.aging ?? []);
        setCases(casesRes.cases);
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
  }, [orgId, reloadKey]);

  async function handleTick() {
    setTickBusy(true);
    setTickError(null);
    setTickStatus(null);
    try {
      const res = await api.engineTick(orgId);
      setTickStatus(engineReportSummary(res.report, 'Collection pass'));
      setReloadKey((key) => key + 1);
    } catch (err) {
      setTickError(errorMessage(err));
    } finally {
      setTickBusy(false);
    }
  }

  const recent = [...cases]
    .sort((a, b) => (a.opened_at < b.opened_at ? 1 : a.opened_at > b.opened_at ? -1 : 0))
    .slice(0, RECENT_LIMIT);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Dashboard</h1>
          <p className="page-sub">What is owed, what is overdue, and what came back.</p>
        </div>
        {!loading && !error && (
          <button
            type="button"
            className="btn btn-primary"
            onClick={handleTick}
            disabled={tickBusy}
          >
            {tickBusy ? 'Running collection pass…' : 'Run collection pass'}
          </button>
        )}
      </div>

      {tickError && (
        <div className="alert" role="alert">
          <p>{tickError}</p>
        </div>
      )}
      {tickStatus && (
        <p className="form-status form-status-panel" role="status">
          {tickStatus}
        </p>
      )}

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading dashboard…
          </span>
          <div className="kpi-row" aria-hidden="true">
            {[0, 1, 2, 3, 4, 5].map((i) => (
              <div className="panel kpi" key={i}>
                <span className="skeleton" />
                <span className="skeleton skeleton-kpi" />
              </div>
            ))}
          </div>
          <div className="panel panel-pad" aria-hidden="true">
            <div className="skeleton skeleton-block" />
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

      {!loading && !error && metrics && (
        <>
          <KpiRow metrics={metrics} />

          <div className="dashboard-grid">
            <section className="panel panel-pad" aria-labelledby="aging-heading">
              <h2 className="panel-title" id="aging-heading">
                Aging
              </h2>
              {aging.length === 0 ? (
                <p className="empty-inline">No unpaid invoices to age yet.</p>
              ) : (
                <div className="table-wrap">
                  <table className="table">
                    <thead>
                      <tr>
                        <th>Bucket</th>
                        <th className="num">Invoices</th>
                        <th className="num">Amount</th>
                      </tr>
                    </thead>
                    <tbody>
                      {aging.map((b) => (
                        <tr key={b.label}>
                          <td>
                            {bucketLabel(b)}
                            {showsRangeHint(b) && (
                              <span className="cell-sub">{bucketRange(b)}</span>
                            )}
                          </td>
                          <td className="num">{b.count}</td>
                          <td className="num">{formatMoney(b.total_cents, 'USD')}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>

            <section className="panel panel-pad" aria-labelledby="recent-heading">
              <div className="panel-head">
                <h2 className="panel-title" id="recent-heading">
                  Recent cases
                </h2>
                {cases.length > 0 && (
                  <button type="button" className="btn btn-secondary" onClick={onViewCases}>
                    All cases
                  </button>
                )}
              </div>
              {recent.length === 0 ? (
                <div className="empty-state empty-state-inline">
                  <h3>No cases yet</h3>
                  <p>
                    Create an invoice to open your first case. It starts in open and moves to past
                    due if it isn&apos;t paid by the due date.
                  </p>
                  <button type="button" className="btn btn-secondary" onClick={onNewInvoice}>
                    New invoice
                  </button>
                </div>
              ) : (
                <div className="table-wrap">
                  <table className="table">
                    <thead>
                      <tr>
                        <th>Case</th>
                        <th>State</th>
                        <th>Invoice</th>
                        <th>Opened</th>
                      </tr>
                    </thead>
                    <tbody>
                      {recent.map((c) => (
                        <tr key={c.id}>
                          <td>
                            <button
                              type="button"
                              className="link-btn mono"
                              onClick={() => onOpenCase(c.id)}
                            >
                              {c.id}
                            </button>
                          </td>
                          <td>
                            <StateBadge state={c.state} />
                          </td>
                          <td className="mono">{c.invoice_id}</td>
                          <td>{formatDate(c.opened_at)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
          </div>
        </>
      )}
    </div>
  );
}
