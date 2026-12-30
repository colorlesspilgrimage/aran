import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import ApprovalsPanel from '../components/ApprovalsPanel';

describe('ApprovalsPanel payload rendering', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('renders money, reasons, draft subject and body, and doc kind for two kinds', async () => {
    const approvals = [
      {
        id: 'appr_1',
        case_id: 'cas_1',
        kind: 'settlement_outside_mandate',
        state: 'pending',
        recommendation: 'Ask for approval before sending the plan.',
        payload: {
          total_cents: 85000,
          written_off_cents: 40050,
          floor_cents: 100000,
          kind: 'installments',
          reasons: ['Total is below the floor.', 'Term exceeds 90 days.'],
          installments: [
            { amount_cents: 42500, due_date: '2027-01-15' },
            { amount_cents: 42500, due_date: '2027-02-15' },
          ],
        },
        created_at: '2026-12-10T09:00:00Z',
      },
      {
        id: 'appr_2',
        case_id: 'cas_1',
        kind: 'legal_doc_send',
        state: 'pending',
        recommendation: 'Review the demand letter before it goes out.',
        payload: {
          doc_kind: 'demand_letter',
          subject: 'Final demand for invoice INV-1042',
          body: 'Please pay the balance within 14 days.',
          template_id: 'demand_v1',
        },
        created_at: '2026-12-11T09:00:00Z',
      },
    ];
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      new Response(JSON.stringify({ approval: { ...approvals[0], state: 'approved' } }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<ApprovalsPanel orgId="org_1" approvals={approvals} currency="USD" onChanged={vi.fn()} />);

    expect(screen.getAllByText('Why this needs you:')).toHaveLength(2);
    expect(screen.getByText(/This settlement goes beyond the mandate/)).toBeInTheDocument();
    expect(screen.getByText(/A legal document is ready to go to the debtor/)).toBeInTheDocument();

    expect(screen.getByText('$850.00')).toBeInTheDocument();
    expect(screen.getByText('$400.50')).toBeInTheDocument();
    expect(screen.getByText('$1,000.00')).toBeInTheDocument();
    expect(screen.getAllByText(/\$425\.00 due Jan 15, 2027/).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/\$425\.00 due Feb 15, 2027/).length).toBeGreaterThan(0);
    expect(screen.getByText('Total is below the floor.')).toBeInTheDocument();
    expect(screen.getByText('Term exceeds 90 days.')).toBeInTheDocument();
    expect(screen.getAllByText('Instalments').length).toBeGreaterThan(0);

    expect(screen.getByText('Demand letter')).toBeInTheDocument();
    expect(screen.queryByText('demand_letter')).not.toBeInTheDocument();
    expect(screen.getByText('Final demand for invoice INV-1042')).toBeInTheDocument();
    expect(screen.getByText('Please pay the balance within 14 days.')).toBeInTheDocument();

    fireEvent.click(screen.getAllByRole('button', { name: 'Approve' })[0]!);
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/approvals/appr_1/decide' &&
            init?.method === 'POST',
        ),
      ).toBe(true),
    );
  });
});
