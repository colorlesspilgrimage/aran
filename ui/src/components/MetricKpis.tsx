import type { AgingBucket, Metrics } from '../api';
import { formatMoney, formatPct } from '../format';

function bucketRange(bucket: AgingBucket): string {
  if (bucket.max_days <= 0) {
    return bucket.min_days <= 0 ? 'Not yet due' : `${bucket.min_days}+ days`;
  }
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

export function KpiRow({ metrics }: { metrics: Metrics }) {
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

export function AgingTable({ aging }: { aging: AgingBucket[] }) {
  if (aging.length === 0) {
    return <p className="empty-inline">No unpaid invoices to age yet.</p>;
  }
  return (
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
                {showsRangeHint(b) && <span className="cell-sub">{bucketRange(b)}</span>}
              </td>
              <td className="num">{b.count}</td>
              <td className="num">{formatMoney(b.total_cents, 'USD')}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
