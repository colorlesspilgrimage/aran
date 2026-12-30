import { useEffect, useState } from 'react';
import {
  api,
  errorMessage,
  exportCasesCsvUrl,
  exportInvoicesCsvUrl,
  exportPaymentsCsvUrl,
  exportZipUrl,
} from '../api';
import type { AgingBucket, Metrics } from '../api';
import { dateDaysAgo, formatDate, todayDate } from '../format';
import { AgingTable, KpiRow } from '../components/MetricKpis';

interface ReportsPageProps {
  orgId: string;
}

export default function ReportsPage({ orgId }: ReportsPageProps) {
  const [from, setFrom] = useState(() => dateDaysAgo(90));
  const [to, setTo] = useState(() => todayDate());
  const [metrics, setMetrics] = useState<Metrics | null>(null);
  const [aging, setAging] = useState<AgingBucket[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [rangeError, setRangeError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    if (!from || !to) {
      setRangeError('Choose a start and end date.');
      setLoading(false);
      return;
    }
    if (from > to) {
      setRangeError('The start date must be on or before the end date.');
      setLoading(false);
      return;
    }
    setRangeError(null);
    let cancelled = false;
    setLoading(true);
    setError(null);
    api
      .getReportSummary(orgId, from, to)
      .then((res) => {
        if (cancelled) return;
        setMetrics(res.metrics);
        setAging(res.aging ?? []);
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
  }, [orgId, from, to, reloadKey]);

  return (
    <div className="page">
      <div className="page-head">
        <div>
          <h1 className="page-title">Reports</h1>
          <p className="page-sub">Summarise collections for a date range and download the data.</p>
        </div>
      </div>

      <section className="panel panel-pad report-controls" aria-label="Report range">
        <div className="field-row report-range">
          <div className="field">
            <label htmlFor="report-from">From</label>
            <input
              id="report-from"
              type="date"
              name="from"
              value={from}
              onChange={(e) => setFrom(e.target.value)}
              aria-invalid={rangeError ? true : undefined}
              aria-describedby={rangeError ? 'report-from-error' : undefined}
            />
          </div>
          <div className="field">
            <label htmlFor="report-to">To</label>
            <input
              id="report-to"
              type="date"
              name="to"
              value={to}
              onChange={(e) => setTo(e.target.value)}
              aria-invalid={rangeError ? true : undefined}
              aria-describedby={rangeError ? 'report-to-error' : undefined}
            />
          </div>
        </div>
        {rangeError && (
          <p className="field-error" id="report-from-error" aria-live="polite">
            {rangeError}
          </p>
        )}
        {metrics && !loading && !error && !rangeError && (
          <p className="hint report-range-note">
            Showing activity from {formatDate(from)} to {formatDate(to)}.
          </p>
        )}
      </section>

      <section className="panel panel-pad report-exports" aria-labelledby="exports-heading">
        <h2 className="panel-title" id="exports-heading">
          Exports
        </h2>
        <p className="hint panel-hint">
          Download organisation records as CSV files or a single zip archive.
        </p>
        <div className="export-actions">
          <a
            className="btn btn-secondary"
            href={exportCasesCsvUrl(orgId)}
            download="cases.csv"
          >
            Download cases CSV
          </a>
          <a
            className="btn btn-secondary"
            href={exportInvoicesCsvUrl(orgId)}
            download="invoices.csv"
          >
            Download invoices CSV
          </a>
          <a
            className="btn btn-secondary"
            href={exportPaymentsCsvUrl(orgId)}
            download="payments.csv"
          >
            Download payments CSV
          </a>
          <a className="btn btn-secondary" href={exportZipUrl(orgId)} download="aran-export.zip">
            Download zip archive
          </a>
        </div>
      </section>

      {loading && (
        <div aria-busy="true">
          <span className="sr-only" role="status">
            Loading report…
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

      {!loading && !error && !rangeError && metrics && (
        <>
          <KpiRow metrics={metrics} />
          {metrics.invoices_total === 0 && (
            <p className="empty-inline report-empty">
              No invoices in this date range. Widen the range or import invoices first.
            </p>
          )}
          <section className="panel panel-pad" aria-labelledby="report-aging-heading">
            <h2 className="panel-title" id="report-aging-heading">
              Aging
            </h2>
            <AgingTable aging={aging} />
          </section>
        </>
      )}
    </div>
  );
}
