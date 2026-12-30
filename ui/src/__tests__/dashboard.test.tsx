import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import Dashboard from '../pages/Dashboard';

function jsonResponse(body: unknown, status: number): Response {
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
  { label: '90+', min_days: 91, max_days: 0, count: 1, total_cents: 5000 },
];

const cases = [
  {
    id: 'cas_old',
    state: 'past_due',
    invoice_id: 'inv_old',
    debtor_id: 'deb_1',
    invoice_number: 'INV-2001',
    debtor_name: 'Acme Ltd',
    outstanding_cents: 90000,
    currency: 'USD',
    rung: 1,
    autonomy: 'approve_sensitive',
    next_action_at: null,
    opened_at: '2026-12-01T09:00:00Z',
  },
  {
    id: 'cas_new',
    state: 'in_contact',
    invoice_id: 'inv_new',
    debtor_id: 'deb_2',
    invoice_number: 'INV-2002',
    debtor_name: 'Globex',
    outstanding_cents: 30000,
    currency: 'USD',
    rung: 2,
    autonomy: 'approve_sensitive',
    next_action_at: null,
    opened_at: '2026-12-10T09:00:00Z',
  },
];

describe('Dashboard', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('renders KPIs, aging buckets, recent cases, and runs a collection pass', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      const method = init?.method ?? 'GET';
      if (method === 'POST' && String(url) === '/api/orgs/org_1/engine/tick') {
        return jsonResponse({ report: { jobs: 2, overdue: 1, reminders: 3, escalated: 1, sent: 2 } }, 200);
      }
      if (String(url) === '/api/orgs/org_1/metrics') {
        return jsonResponse({ metrics, aging }, 200);
      }
      if (String(url) === '/api/orgs/org_1/cases') {
        return jsonResponse({ cases }, 200);
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);
    const onOpenCase = vi.fn();

    render(
      <Dashboard
        orgId="org_1"
        onOpenCase={onOpenCase}
        onNewInvoice={vi.fn()}
        onViewCases={vi.fn()}
      />,
    );

    expect(screen.getByText('Loading dashboard…')).toBeInTheDocument();

    expect(await screen.findByRole('heading', { name: 'Dashboard' })).toBeInTheDocument();

    const kpis = screen.getByText('Outstanding').closest('.kpi-row') as HTMLElement;
    expect(within(kpis).getByText('$4,250.00')).toBeInTheDocument();
    expect(within(kpis).getByText('Overdue')).toBeInTheDocument();
    expect(within(kpis).getByText('$1,200.00')).toBeInTheDocument();
    expect(within(kpis).getByText('Recovered')).toBeInTheDocument();
    expect(within(kpis).getByText('$3,050.00')).toBeInTheDocument();
    expect(within(kpis).getByText('Paid on time')).toBeInTheDocument();
    expect(within(kpis).getByText('82.5%')).toBeInTheDocument();
    expect(within(kpis).getByText('Open cases')).toBeInTheDocument();
    expect(within(kpis).getByText('Pending approvals')).toBeInTheDocument();
    expect(within(kpis).getByText('2')).toBeInTheDocument();

    const agingSection = screen.getByRole('region', { name: 'Aging' });
    expect(within(agingSection).getByText('Current')).toBeInTheDocument();
    expect(within(agingSection).getByText('1–30 days')).toBeInTheDocument();
    expect(within(agingSection).getByText('$900.00')).toBeInTheDocument();
    expect(within(agingSection).getByText('$3,000.00')).toBeInTheDocument();
    expect(within(agingSection).getByText('Not yet due')).toBeInTheDocument();
    expect(within(agingSection).getByText('90+')).toBeInTheDocument();
    expect(within(agingSection).getByText('91+ days')).toBeInTheDocument();

    const recentSection = screen.getByRole('region', { name: 'Recent cases' });
    const recent = within(recentSection).getAllByRole('button', { name: /^INV-/ });
    expect(recent.map((el) => el.textContent)).toEqual(['INV-2002', 'INV-2001']);
    fireEvent.click(recent[0] as HTMLElement);
    expect(onOpenCase).toHaveBeenCalledWith('cas_new');

    fireEvent.click(screen.getByRole('button', { name: 'Run collection pass' }));

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/orgs/org_1/engine/tick',
        expect.objectContaining({ method: 'POST', credentials: 'include' }),
      ),
    );
    expect(
      await screen.findByText(
        'Collection pass finished: 1 marked overdue, 3 reminders, 1 escalated, 2 messages sent.',
      ),
    ).toBeInTheDocument();
    await waitFor(() => {
      const metricCalls = fetchMock.mock.calls.filter(
        ([url]) => String(url) === '/api/orgs/org_1/metrics',
      );
      expect(metricCalls.length).toBeGreaterThanOrEqual(2);
    });
  });

  it('shows an error with retry when the dashboard cannot load', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockImplementation(async () =>
        jsonResponse({ error: { code: 'forbidden', message: 'not a member of this org' } }, 403),
      );
    vi.stubGlobal('fetch', fetchMock);

    render(
      <Dashboard
        orgId="org_1"
        onOpenCase={vi.fn()}
        onNewInvoice={vi.fn()}
        onViewCases={vi.fn()}
      />,
    );

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('not a member of this org');

    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(4));
  });

  it('teaches the next step when there are no cases yet', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url) => {
      if (String(url).endsWith('/metrics')) {
        return jsonResponse({ metrics: { ...metrics, invoices_total: 0 }, aging: [] }, 200);
      }
      return jsonResponse({ cases: [] }, 200);
    });
    vi.stubGlobal('fetch', fetchMock);
    const onNewInvoice = vi.fn();

    render(
      <Dashboard
        orgId="org_1"
        onOpenCase={vi.fn()}
        onNewInvoice={onNewInvoice}
        onViewCases={vi.fn()}
      />,
    );

    expect(await screen.findByRole('heading', { name: 'No cases yet' })).toBeInTheDocument();
    expect(screen.getByText('No unpaid invoices to age yet.')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'New invoice' }));
    expect(onNewInvoice).toHaveBeenCalledTimes(1);
  });
});