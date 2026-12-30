import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import CaseList from '../pages/CaseList';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const sampleCases = [
  {
    id: 'cas_1',
    state: 'past_due',
    invoice_id: 'inv_1',
    debtor_id: 'deb_1',
    invoice_number: 'INV-1001',
    debtor_name: 'Acme Ltd',
    amount_cents: 125000,
    outstanding_cents: 125000,
    currency: 'USD',
    due_date: '2026-12-15',
    rung: 1,
    autonomy: 'approve_sensitive',
    next_action_at: '2026-12-31T15:00:00Z',
    opened_at: '2026-12-01T09:00:00Z',
  },
  {
    id: 'cas_2',
    state: 'open',
    invoice_id: 'inv_2',
    debtor_id: 'deb_2',
    invoice_number: 'INV-1002',
    debtor_name: 'Globex',
    amount_cents: 48000,
    outstanding_cents: 48000,
    currency: 'USD',
    due_date: '2027-01-10',
    rung: 0,
    autonomy: 'draft_only',
    next_action_at: null,
    opened_at: '2026-12-10T09:00:00Z',
  },
];

describe('CaseList', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('renders case rows and opens a case when clicked', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockImplementation(async () => jsonResponse({ cases: sampleCases }, 200));
    vi.stubGlobal('fetch', fetchMock);
    const onOpenCase = vi.fn();
    const onNewInvoice = vi.fn();

    render(
      <CaseList orgId="org_1" onOpenCase={onOpenCase} onNewInvoice={onNewInvoice} />,
    );

    expect(screen.getByText('Loading cases…')).toBeInTheDocument();

    const first = await screen.findByRole('button', { name: 'INV-1001' });
    expect(screen.getByRole('button', { name: 'INV-1002' })).toBeInTheDocument();
    expect(screen.getByText('Globex')).toBeInTheDocument();
    expect(screen.getByText('Acme Ltd')).toBeInTheDocument();
    const table = screen.getByRole('table');
    expect(within(table).getByText('past due')).toBeInTheDocument();
    expect(within(table).getByText('approve sensitive')).toBeInTheDocument();

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/cases',
      expect.objectContaining({ method: 'GET', credentials: 'include' }),
    );

    fireEvent.click(first);
    expect(onOpenCase).toHaveBeenCalledWith('cas_1');

    fireEvent.click(screen.getByRole('button', { name: 'New invoice' }));
    expect(onNewInvoice).toHaveBeenCalledTimes(1);
  });

  it('shows an empty state when there are no cases', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockImplementation(async () => jsonResponse({ cases: [] }, 200));
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseList orgId="org_1" onOpenCase={vi.fn()} onNewInvoice={vi.fn()} />);

    expect(await screen.findByText('No cases yet')).toBeInTheDocument();
    expect(screen.queryByRole('table')).not.toBeInTheDocument();
  });

  it('passes the selected state filter to the API', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockImplementation(async () => jsonResponse({ cases: [] }, 200));
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseList orgId="org_1" onOpenCase={vi.fn()} onNewInvoice={vi.fn()} />);
    await screen.findByText('No cases yet');

    fireEvent.change(screen.getByLabelText('Filter by state'), {
      target: { value: 'past_due' },
    });

    await waitFor(() =>
      expect(fetchMock).toHaveBeenCalledWith(
        '/api/orgs/org_1/cases?state=past_due',
        expect.objectContaining({ credentials: 'include' }),
      ),
    );
    expect(await screen.findByRole('heading', { name: 'No cases in past due' })).toBeInTheDocument();
  });

  it('shows the API error message when loading fails', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockImplementation(async () =>
        jsonResponse({ error: { code: 'forbidden', message: 'not a member of this org' } }, 403),
      );
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseList orgId="org_1" onOpenCase={vi.fn()} onNewInvoice={vi.fn()} />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('not a member of this org');
  });
});