import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import CaseDetail from '../pages/CaseDetail';
import type { Mandate } from '../api';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const baseCase = {
  id: 'cas_1',
  state: 'in_contact',
  invoice_id: 'inv_1',
  debtor_id: 'deb_1',
  rung: 1,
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

const baseDetail = {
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
  agent_runs: [
    {
      id: 'run_1',
      trigger: 'manual',
      started_at: '2026-12-05T10:00:00Z',
      finished_at: '2026-12-05T10:00:02Z',
      outcome: 'completed',
      model_calls: 2,
      cost_micro: 150000,
      error: '',
    },
  ],
  llm_calls: [
    {
      id: 'llm_1',
      task: 'draft_message',
      provider: 'openai',
      model: 'gpt-4o-mini',
      prompt_version: 'draft_v3',
      input_tokens: 1200,
      output_tokens: 300,
      cost_micro: 100000,
      at: '2026-12-05T10:00:01Z',
    },
    {
      id: 'llm_2',
      task: 'draft_message',
      provider: 'openai',
      model: 'gpt-4o-mini',
      prompt_version: 'draft_v3',
      input_tokens: 800,
      output_tokens: 100,
      cost_micro: 50000,
      at: '2026-12-05T10:00:02Z',
    },
  ],
  mandate: null as Mandate | null,
};

function stubCaseFetch(options: { mandate?: Mandate | null; withRuns?: boolean } = {}) {
  let savedMandate: Mandate | null = options.mandate ?? null;
  const detail = {
    ...baseDetail,
    ...(options.withRuns === false ? { agent_runs: [], llm_calls: [] } : {}),
  };
  const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
    const path = String(url);
    const method = init?.method ?? 'GET';
    if (path === '/api/orgs/org_1/cases/cas_1/mandate' && method === 'GET') {
      return jsonResponse({
        mandate: savedMandate,
        history: savedMandate ? [savedMandate] : [],
      });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/mandate' && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
      savedMandate = {
        id: 'mand_2',
        version: 2,
        floor_cents: Number(body.floor_cents),
        max_installments: Number(body.max_installments),
        max_term_days: Number(body.max_term_days),
        max_discount_bps: Number(body.max_discount_bps),
        allow_late_fee_waiver: Boolean(body.allow_late_fee_waiver),
        expires_at: String(body.expires_at ?? ''),
        created_by: 'user_1',
        created_at: '2026-12-06T09:00:00Z',
      };
      return jsonResponse({ mandate: savedMandate });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/legal-docs' && method === 'GET') {
      return jsonResponse({ legal_docs: [] });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/limitation' && method === 'GET') {
      return jsonResponse({ known: false });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/agent' && method === 'POST') {
      return jsonResponse({
        result: {
          outcome: 'completed',
          case_state: 'in_contact',
          cost_micro: 250000,
          model_calls: 3,
          detail: 'Drafted a reminder message.',
        },
      });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/autonomy' && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as { autonomy: string };
      return jsonResponse({ case: { ...baseCase, autonomy: body.autonomy } });
    }
    if (path === '/api/orgs/org_1/cases/cas_1' && method === 'GET') {
      return jsonResponse({ ...detail, mandate: savedMandate });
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

describe('Agent and mandate panels', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('runs the agent and shows the outcome, runs, and grouped model calls', async () => {
    const fetchMock = stubCaseFetch();
    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const agent = screen.getByRole('region', { name: 'Agent' });
    expect(within(agent).getAllByText('Completed').length).toBeGreaterThanOrEqual(1);
    expect(within(agent).getAllByText('$0.15').length).toBeGreaterThanOrEqual(1);
    expect(within(agent).getByText('Draft message')).toBeInTheDocument();
    expect(within(agent).getByText(/2 calls · 2400 tokens · \$0\.15/)).toBeInTheDocument();
    expect(within(agent).getAllByText('draft_v3')).toHaveLength(2);
    const details = within(agent).getByText('Draft message').closest('details');
    expect(details).not.toHaveAttribute('open');

    fireEvent.click(within(agent).getByRole('button', { name: 'Run agent' }));

    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([url, init]) =>
          String(url) === '/api/orgs/org_1/cases/cas_1/agent' && init?.method === 'POST',
      );
      expect(call).toBeTruthy();
    });
    expect(
      await screen.findByText(/Agent run finished: Completed · 3 model calls · \$0\.25\./),
    ).toBeInTheDocument();
    expect(screen.getByText(/Drafted a reminder message\./)).toBeInTheDocument();
  });

  it('saves a mandate with PUT and renders the new version', async () => {
    const fetchMock = stubCaseFetch({ withRuns: false });
    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const mandate = await screen.findByRole('region', { name: 'Mandate' });
    fireEvent.click(await within(mandate).findByRole('button', { name: 'Set mandate' }));

    fireEvent.change(within(mandate).getByLabelText('Floor amount'), { target: { value: '800' } });
    fireEvent.change(within(mandate).getByLabelText('Max instalments'), {
      target: { value: '3' },
    });
    fireEvent.change(within(mandate).getByLabelText('Max term (days)'), {
      target: { value: '90' },
    });
    fireEvent.change(within(mandate).getByLabelText('Max discount (%)'), {
      target: { value: '15' },
    });
    fireEvent.change(within(mandate).getByLabelText('Expires on'), {
      target: { value: '2027-03-01' },
    });
    fireEvent.click(within(mandate).getByLabelText('Allow late fee waiver'));
    fireEvent.click(within(mandate).getByRole('button', { name: 'Save mandate' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/mandate' && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const put = writeCall(fetchMock, '/api/orgs/org_1/cases/cas_1/mandate');
    expect(put.body).toEqual({
      floor_cents: 80000,
      max_installments: 3,
      max_term_days: 90,
      max_discount_bps: 1500,
      allow_late_fee_waiver: true,
      expires_at: '2027-03-01',
    });
    expect(await screen.findByText('Mandate saved as version 2.')).toBeInTheDocument();
    expect(within(mandate).getAllByText('Version 2').length).toBeGreaterThan(0);
    expect(within(mandate).getByText('$800.00')).toBeInTheDocument();
    expect(within(mandate).getByText('15%')).toBeInTheDocument();
  });
});
