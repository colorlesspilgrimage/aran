import { useEffect, useMemo, useState } from 'react';
import { api, errorMessage } from '../api';
import type { AgingBucket, CaseRow, Metrics } from '../api';
import {
  engineReportSummary,
  formatDate,
  formatMoney,
} from '../format';
import StateBadge from '../components/StateBadge';
import { AgingTable, KpiRow } from '../components/MetricKpis';
import OnboardingChecklist from '../components/OnboardingChecklist';

interface DashboardProps {
  orgId: string;
  onOpenCase: (caseId: string) => void;
  onNewInvoice: () => void;
  onViewCases: () => void;
  onOpenImport?: () => void;
  onOpenSettings?: () => void;
  showOnboarding?: boolean;
}

const RECENT_LIMIT = 6;

export default function Dashboard({
  orgId,
  onOpenCase,
  onNewInvoice,
  onViewCases,
  onOpenImport,
  onOpenSettings,
  showOnboarding = false,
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

  const recent = useMemo(
    () =>
      [...cases]
        .sort((a, b) => (a.opened_at < b.opened_at ? 1 : a.opened_at > b.opened_at ? -1 : 0))
        .slice(0, RECENT_LIMIT),
    [cases],
  );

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
          {showOnboarding && onOpenImport && onOpenSettings && (
            <OnboardingChecklist
              orgId={orgId}
              onImport={onOpenImport}
              onSettings={onOpenSettings}
            />
          )}

          <KpiRow metrics={metrics} />

          <div className="dashboard-grid">
            <section className="panel panel-pad" aria-labelledby="aging-heading">
              <h2 className="panel-title" id="aging-heading">
                Aging
              </h2>
              <AgingTable aging={aging} />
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
                        <th>Invoice</th>
                        <th>State</th>
                        <th>Debtor</th>
                        <th className="num">Balance</th>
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
                              {c.invoice_number || c.invoice_id}
                            </button>
                          </td>
                          <td>
                            <StateBadge state={c.state} />
                          </td>
                          <td>{c.debtor_name || <span className="mono">{c.debtor_id}</span>}</td>
                          <td className="num">
                            {typeof c.outstanding_cents === 'number'
                              ? formatMoney(c.outstanding_cents, c.currency || 'USD')
                              : '—'}
                          </td>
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
