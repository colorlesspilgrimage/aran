import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import CaseDetail from '../pages/CaseDetail';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const baseCase = {
  id: 'cas_1',
  state: 'negotiating',
  invoice_id: 'inv_1',
  debtor_id: 'deb_1',
  rung: 2,
  autonomy: 'approve_sensitive',
  next_action_at: null,
  opened_at: '2026-12-01T09:00:00Z',
};

const baseInvoice = {
  number: 'INV-1042',
  amount_cents: 125050,
  currency: 'USD',
  due_date: '2026-12-31',
  status: 'open',
  paid_cents: 25050,
};

function detailWith(overrides: Record<string, unknown> = {}) {
  return {
    case: baseCase,
    invoice: baseInvoice,
    transitions: [],
    messages: [],
    contacts: [],
    payments: [],
    approvals: [],
    ptps: [],
    settlements: [],
    disputes: [],
    legal_docs: [],
    agent_runs: [],
    llm_calls: [],
    mandate: null,
    ...overrides,
  };
}

function stubFetch(handler: (url: string, method: string, init?: RequestInit) => Response | null, detail: unknown) {
  const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
    const path = String(url);
    const method = init?.method ?? 'GET';
    const handled = handler(path, method, init);
    if (handled) return handled;
    if (path === '/api/orgs/org_1/cases/cas_1' && method === 'GET') {
      return jsonResponse(detail);
    }
    if (path === '/api/orgs/org_1/cases/cas_1/mandate' && method === 'GET') {
      return jsonResponse({ mandate: null, history: [] });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/legal-docs' && method === 'GET') {
      return jsonResponse({ legal_docs: [] });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/limitation' && method === 'GET') {
      return jsonResponse({ known: false });
    }
    return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function writeCall(fetchMock: ReturnType<typeof vi.fn<typeof fetch>>, path: string) {
  const call = fetchMock.mock.calls.find(
    ([url, init]) => String(url) === path && (init?.method ?? 'GET') !== 'GET',
  );
  expect(call, `expected a write to ${path}`).toBeTruthy();
  const [, init] = call as [RequestInfo | URL, RequestInit | undefined];
  return {
    init: init ?? {},
    body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null,
  };
}

describe('Negotiation and dispute panels', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('proposes a settlement and shows check reasons and the approval notice', async () => {
    const fetchMock = stubFetch((url, method, init) => {
      if (url === '/api/orgs/org_1/cases/cas_1/settlements' && method === 'POST') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse({
          settlement: {
            id: 'set_2',
            version: 1,
            kind: body.kind,
            total_cents: body.total_cents,
            written_off_cents: 56050,
            state: 'proposed',
            terms: {},
            created_at: '2026-12-06T09:00:00Z',
          },
          check: {
            allowed: false,
            reasons: ['Total is $300.00 below the floor.', 'Plan runs beyond the maximum term.'],
            floor_cents: 100000,
            written_off_cents: 56050,
            needs_approval: true,
          },
          approval_id: 'appr_9',
        });
      }
      return null;
    }, detailWith());

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const negotiation = screen.getByRole('region', { name: 'Negotiation' });
    fireEvent.click(within(negotiation).getByRole('button', { name: 'New proposal' }));

    fireEvent.change(within(negotiation).getByLabelText('Kind'), {
      target: { value: 'installments' },
    });
    fireEvent.change(within(negotiation).getByLabelText('Total'), { target: { value: '700' } });

    fireEvent.click(within(negotiation).getByRole('button', { name: 'Add instalment' }));
    fireEvent.click(within(negotiation).getByRole('button', { name: 'Add instalment' }));
    expect(within(negotiation).getByLabelText('Instalment 3 amount')).toBeInTheDocument();
    fireEvent.click(within(negotiation).getByRole('button', { name: 'Remove instalment 3' }));

    fireEvent.change(within(negotiation).getByLabelText('Instalment 1 amount'), {
      target: { value: '300' },
    });
    fireEvent.change(within(negotiation).getByLabelText('Instalment 1 due date'), {
      target: { value: '2027-01-15' },
    });
    fireEvent.change(within(negotiation).getByLabelText('Instalment 2 amount'), {
      target: { value: '400' },
    });
    fireEvent.change(within(negotiation).getByLabelText('Instalment 2 due date'), {
      target: { value: '2027-02-15' },
    });
    fireEvent.click(within(negotiation).getByLabelText('Waive late fees'));
    fireEvent.change(within(negotiation).getByLabelText('Note'), {
      target: { value: 'Debtor asked for two payments.' },
    });
    fireEvent.click(within(negotiation).getByRole('button', { name: 'Save proposal' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/settlements' &&
            init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const post = writeCall(fetchMock, '/api/orgs/org_1/cases/cas_1/settlements');
    expect(post.body).toEqual({
      kind: 'installments',
      total_cents: 70000,
      installments: [
        { amount_cents: 30000, due_date: '2027-01-15' },
        { amount_cents: 40000, due_date: '2027-02-15' },
      ],
      late_fee_waived: true,
      note: 'Debtor asked for two payments.',
    });

    expect(await screen.findByText('Outside mandate')).toBeInTheDocument();
    expect(screen.getByText('Total is $300.00 below the floor.')).toBeInTheDocument();
    expect(screen.getByText('Plan runs beyond the maximum term.')).toBeInTheDocument();
    expect(screen.getByText('Needs approval')).toBeInTheDocument();
    expect(
      screen.getByText(/This proposal needs approval before it can be accepted\. Approval appr_9 was raised\./),
    ).toBeInTheDocument();
    expect(within(negotiation).getByText('$1,000.00')).toBeInTheDocument();
    expect(within(negotiation).getByText('$560.50')).toBeInTheDocument();
  });

  it('accepts a settlement through the accept endpoint and shows the schedule', async () => {
    const proposed = {
      id: 'set_1',
      version: 1,
      kind: 'installments',
      total_cents: 90000,
      written_off_cents: 10000,
      state: 'proposed',
      terms: {},
      created_at: '2026-12-05T09:00:00Z',
    };
    const fetchMock = stubFetch(
      (url, method) => {
        if (url === '/api/orgs/org_1/cases/cas_1/settlements/set_1/accept' && method === 'POST') {
          return jsonResponse({
            settlement: { ...proposed, state: 'agreed' },
            installments: [
              { id: 'inst_1', seq: 1, amount_cents: 45000, due_date: '2027-01-15', state: 'due' },
              { id: 'inst_2', seq: 2, amount_cents: 45000, due_date: '2027-02-15', state: 'due' },
            ],
          });
        }
        return null;
      },
      detailWith({ settlements: [proposed] }),
    );

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const negotiation = screen.getByRole('region', { name: 'Negotiation' });
    expect(within(negotiation).getByText('Proposed')).toBeInTheDocument();
    fireEvent.click(within(negotiation).getByRole('button', { name: 'Accept' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/settlements/set_1/accept' &&
            init?.method === 'POST',
        ),
      ).toBe(true),
    );
    expect(await screen.findByText('Settlement accepted.')).toBeInTheDocument();
    expect(within(negotiation).getByText('Agreed')).toBeInTheDocument();
    expect(
      within(negotiation).getByRole('heading', { name: 'Instalment schedule' }),
    ).toBeInTheDocument();
    expect(within(negotiation).getAllByText('$450.00')).toHaveLength(2);
    expect(within(negotiation).getByText('Feb 15, 2027')).toBeInTheDocument();
  });

  it('opens a dispute and resolves it with an outcome and note', async () => {
    const fetchMock = stubFetch(
      (url, method, init) => {
        if (url === '/api/orgs/org_1/cases/cas_1/disputes' && method === 'POST') {
          const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
          return jsonResponse({
            dispute: {
              id: 'disp_1',
              reason: body.reason,
              claimed_cents: body.claimed_cents,
              state: 'open',
              opened_at: '2026-12-06T09:00:00Z',
            },
          });
        }
        if (
          url === '/api/orgs/org_1/cases/cas_1/disputes/disp_1/resolve' &&
          method === 'POST'
        ) {
          const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
          return jsonResponse({
            dispute: {
              id: 'disp_1',
              reason: 'Invoice total is wrong',
              claimed_cents: 25050,
              state: body.outcome === 'conceded' ? 'conceded' : 'resolved_creditor',
              opened_at: '2026-12-06T09:00:00Z',
              closed_at: '2026-12-07T09:00:00Z',
            },
          });
        }
        return null;
      },
      detailWith(),
    );

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const disputes = screen.getByRole('region', { name: 'Disputes' });
    fireEvent.click(within(disputes).getByRole('button', { name: 'Open dispute' }));
    fireEvent.click(within(disputes).getByRole('button', { name: 'Save dispute' }));
    expect(
      await within(disputes).findByText('Describe what the debtor is disputing.'),
    ).toBeInTheDocument();

    fireEvent.change(within(disputes).getByLabelText('Reason'), {
      target: { value: 'Invoice total is wrong' },
    });
    fireEvent.change(within(disputes).getByLabelText('Claimed amount'), {
      target: { value: '250.50' },
    });
    fireEvent.click(within(disputes).getByRole('button', { name: 'Save dispute' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/disputes' && init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const openPost = writeCall(fetchMock, '/api/orgs/org_1/cases/cas_1/disputes');
    expect(openPost.body).toEqual({ reason: 'Invoice total is wrong', claimed_cents: 25050 });
    expect(await screen.findByText('Dispute opened.')).toBeInTheDocument();
    expect(within(disputes).getByText('Open')).toBeInTheDocument();
    expect(within(disputes).getByText('Claimed $250.50')).toBeInTheDocument();

    fireEvent.change(within(disputes).getByLabelText('Outcome'), {
      target: { value: 'conceded' },
    });
    fireEvent.change(within(disputes).getByLabelText('Note'), {
      target: { value: 'Duplicate line item' },
    });
    fireEvent.click(within(disputes).getByRole('button', { name: 'Resolve dispute' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/disputes/disp_1/resolve' &&
            init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const resolvePost = writeCall(
      fetchMock,
      '/api/orgs/org_1/cases/cas_1/disputes/disp_1/resolve',
    );
    expect(resolvePost.body).toEqual({ outcome: 'conceded', note: 'Duplicate line item' });
    expect(await screen.findByText('Dispute resolved.')).toBeInTheDocument();
    expect(within(disputes).getByText('Conceded')).toBeInTheDocument();
  });
});
