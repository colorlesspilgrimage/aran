import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import ReportsPage from '../pages/Reports';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const metrics = {
  invoices_total: 12,
  invoices_open: 7,
  invoices_paid_on_time: 3,
  invoices_paid_late: 1,
  invoices_settled: 1,
  invoices_written_off: 0,
  outstanding_cents: 425000,
  overdue_cents: 120000,
  recovered_cents: 305000,
  written_off_cents: 0,
  paid_on_time_pct: 82.5,
  avg_days_to_pay: 18.4,
  messages_sent: 14,
  replies_received: 5,
  ptps_open: 2,
  ptps_kept: 1,
  ptps_broken: 0,
  approvals_pending: 2,
  firewall_blocks: 0,
  llm_cost_micro: 1200,
  lookup_cost_micro: 300,
  discovery_lookups: 4,
};

const aging = [
  { label: 'Current', min_days: 0, max_days: 0, count: 2, total_cents: 90000 },
  { label: '1–30 days', min_days: 1, max_days: 30, count: 4, total_cents: 300000 },
];

describe('ReportsPage', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('renders summary KPIs, aging, and export links for the selected range', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url.startsWith('/api/orgs/org_1/reports/summary?')) {
        return jsonResponse(
          {
            metrics,
            aging,
            range: { from: '2026-10-01', to: '2026-12-30' },
          },
          200,
        );
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<ReportsPage orgId="org_1" />);

    expect(screen.getByText('Loading report…')).toBeInTheDocument();
    expect(await screen.findByRole('heading', { name: 'Reports' })).toBeInTheDocument();

    const summaryCall = String(fetchMock.mock.calls[0]?.[0]);
    const match = /^\/api\/orgs\/org_1\/reports\/summary\?from=(\d{4}-\d{2}-\d{2})&to=(\d{4}-\d{2}-\d{2})$/.exec(
      summaryCall,
    );
    expect(match).toBeTruthy();
    const matchFrom = match?.[1] ?? '';
    const matchTo = match?.[2] ?? '';
    expect(matchFrom.length).toBe(10);
    expect(matchTo.length).toBe(10);
    expect(matchFrom <= matchTo).toBe(true);

    expect(await screen.findByText('$4,250.00')).toBeInTheDocument();
    expect(screen.getByText('$1,200.00')).toBeInTheDocument();
    expect(screen.getByText('$3,050.00')).toBeInTheDocument();
    expect(screen.getByText('82.5%')).toBeInTheDocument();

    const agingSection = screen.getByRole('region', { name: 'Aging' });
    expect(within(agingSection).getByText('Current')).toBeInTheDocument();
    expect(within(agingSection).getByText('1–30 days')).toBeInTheDocument();
    expect(within(agingSection).getByText('$900.00')).toBeInTheDocument();

    const casesLink = screen.getByRole('link', { name: 'Download cases CSV' });
    expect(casesLink).toHaveAttribute('href', '/api/orgs/org_1/export/cases.csv');
    expect(casesLink).toHaveAttribute('download');

    const invoicesLink = screen.getByRole('link', { name: 'Download invoices CSV' });
    expect(invoicesLink).toHaveAttribute('href', '/api/orgs/org_1/export/invoices.csv');
    expect(invoicesLink).toHaveAttribute('download');

    const paymentsLink = screen.getByRole('link', { name: 'Download payments CSV' });
    expect(paymentsLink).toHaveAttribute('href', '/api/orgs/org_1/export/payments.csv');
    expect(paymentsLink).toHaveAttribute('download');

    const zipLink = screen.getByRole('link', { name: 'Download zip archive' });
    expect(zipLink).toHaveAttribute('href', '/api/orgs/org_1/export.zip');
    expect(zipLink).toHaveAttribute('download');

    fireEvent.change(screen.getByLabelText('From'), { target: { value: '2026-01-15' } });
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(([url]) =>
          String(url).includes('/reports/summary?from=2026-01-15&to='),
        ),
      ).toBe(true),
    );
  });

  it('shows empty states when there is no activity in the range', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse(
        {
          metrics: { ...metrics, invoices_total: 0, invoices_open: 0 },
          aging: [],
          range: { from: '2026-01-01', to: '2026-01-31' },
        },
        200,
      ),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<ReportsPage orgId="org_1" />);

    expect(
      await screen.findByText('No invoices in this date range. Widen the range or import invoices first.'),
    ).toBeInTheDocument();
    expect(screen.getByText('No unpaid invoices to age yet.')).toBeInTheDocument();
  });

  it('shows an error with retry when the report cannot load', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({ error: { code: 'forbidden', message: 'not a member of this org' } }, 403),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<ReportsPage orgId="org_1" />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('not a member of this org');
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(2));
  });
});
