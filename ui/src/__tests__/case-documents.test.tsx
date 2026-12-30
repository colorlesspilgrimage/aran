import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import CaseDetail from '../pages/CaseDetail';
import type { LegalDoc } from '../api';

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
  agent_runs: [],
  llm_calls: [],
  mandate: null,
};

const docSha = 'abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789';
const bundleSha = '1111222233334444555566667777888899990000aaaabbbbccccddddeeeeffff';

function stubFetch() {
  let docs: LegalDoc[] = [];
  const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
    const path = String(url);
    const method = init?.method ?? 'GET';
    if (path === '/api/orgs/org_1/cases/cas_1/legal-docs' && method === 'GET') {
      return jsonResponse({ legal_docs: docs });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/legal-docs' && method === 'POST') {
      const body = JSON.parse(String(init?.body)) as { kind: string };
      const doc: LegalDoc = {
        id: 'doc_1',
        kind: body.kind,
        template_id: 'pre_action_v2',
        sha256: docSha,
        approval_id: 'appr_2',
        created_at: '2026-12-06T09:00:00Z',
      };
      docs = [doc, ...docs];
      return jsonResponse({ legal_doc: doc });
    }
    if (
      path === '/api/orgs/org_1/cases/cas_1/legal-docs/doc_1/download' &&
      method === 'GET'
    ) {
      return new Response('Dear debtor, pay now.', {
        status: 200,
        headers: { 'Content-Type': 'text/plain' },
      });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/bundle' && method === 'POST') {
      return jsonResponse({
        bundle: {
          id: 'bun_1',
          path: '/tmp/bundle.zip',
          sha256: bundleSha,
          created_at: '2026-12-06T10:00:00Z',
        },
      });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/limitation' && method === 'GET') {
      return jsonResponse({ known: true, deadline: '2030-01-15' });
    }
    if (path === '/api/orgs/org_1/cases/cas_1/mandate' && method === 'GET') {
      return jsonResponse({ mandate: null, history: [] });
    }
    if (path === '/api/orgs/org_1/cases/cas_1' && method === 'GET') {
      return jsonResponse(baseDetail);
    }
    return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

describe('Documents panel', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('generates a legal document and opens its text from the download link', async () => {
    const fetchMock = stubFetch();
    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const documents = await screen.findByRole('region', { name: 'Documents' });
    expect(
      await within(documents).findByText('Limitation deadline: Jan 15, 2030'),
    ).toBeInTheDocument();

    fireEvent.change(within(documents).getByLabelText('Document kind'), {
      target: { value: 'pre_action' },
    });
    fireEvent.click(within(documents).getByRole('button', { name: 'Generate document' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/legal-docs' &&
            init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const postCall = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/api/orgs/org_1/cases/cas_1/legal-docs' && init?.method === 'POST',
    );
    const postInit = postCall?.[1] as RequestInit;
    expect(JSON.parse(String(postInit.body))).toEqual({ kind: 'pre_action' });

    expect(await screen.findByText('Pre-action notice generated.')).toBeInTheDocument();
    expect(within(documents).getAllByText('Pre-action notice').length).toBeGreaterThan(0);
    expect(within(documents).getByText('abcdef012345')).toBeInTheDocument();
    expect(within(documents).getByText('Approval appr_2')).toBeInTheDocument();

    fireEvent.click(within(documents).getByRole('link', { name: 'Open text' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/legal-docs/doc_1/download' &&
            (init?.method ?? 'GET') === 'GET',
        ),
      ).toBe(true),
    );
    expect(await within(documents).findByText('Dear debtor, pay now.')).toBeInTheDocument();
    expect(within(documents).getByRole('heading', { name: 'Document text' })).toBeInTheDocument();
  });

  it('builds an evidence bundle and shows its sha256', async () => {
    const fetchMock = stubFetch();
    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    const documents = await screen.findByRole('region', { name: 'Documents' });
    fireEvent.click(
      await within(documents).findByRole('button', { name: 'Build evidence bundle' }),
    );

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/bundle' && init?.method === 'POST',
        ),
      ).toBe(true),
    );
    expect(await within(documents).findByText(bundleSha)).toBeInTheDocument();
    expect(within(documents).getByText(/Evidence bundle built/)).toBeInTheDocument();
  });
});
