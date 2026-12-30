import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import App from '../App';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const metrics = {
  invoices_total: 0,
  invoices_open: 0,
  invoices_paid_on_time: 0,
  invoices_paid_late: 0,
  invoices_settled: 0,
  invoices_written_off: 0,
  outstanding_cents: 0,
  overdue_cents: 0,
  recovered_cents: 0,
  written_off_cents: 0,
  paid_on_time_pct: 0,
  avg_days_to_pay: 0,
  messages_sent: 0,
  replies_received: 0,
  ptps_open: 0,
  ptps_kept: 0,
  ptps_broken: 0,
  approvals_pending: 0,
  firewall_blocks: 0,
  llm_cost_micro: 0,
  lookup_cost_micro: 0,
  discovery_lookups: 0,
};

describe('Signup and onboarding', () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    window.localStorage.clear();
  });

  it('creates an organisation for a new user and shows a dismissible onboarding checklist', async () => {
    let meCalls = 0;
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url === '/api/me' && method === 'GET') {
        meCalls += 1;
        if (meCalls === 1) {
          return jsonResponse({ error: { code: 'unauthorized', message: 'Sign in first' } }, 401);
        }
        return jsonResponse(
          { user: { id: 'usr_1', email: 'new@acme.test', name: '' }, orgs: [] },
          200,
        );
      }
      if (url === '/api/auth/request-code' && method === 'POST') {
        return new Response(null, { status: 204 });
      }
      if (url === '/api/auth/verify' && method === 'POST') {
        return jsonResponse({ user: { id: 'usr_1', email: 'new@acme.test', name: '' } }, 200);
      }
      if (url === '/api/orgs' && method === 'POST') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse(
          { org: { id: 'org_1', name: body.name }, role: 'owner' },
          201,
        );
      }
      if (url === '/api/orgs/org_1/metrics') {
        return jsonResponse({ metrics, aging: [] }, 200);
      }
      if (url === '/api/orgs/org_1/cases') {
        return jsonResponse({ cases: [] }, 200);
      }
      return jsonResponse({ error: { code: 'not_found', message: `unexpected ${url}` } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<App />);

    await screen.findByRole('heading', { name: 'Sign in' });
    fireEvent.change(screen.getByLabelText('Email'), {
      target: { value: 'new@acme.test' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Send sign-in code' }));

    fireEvent.change(await screen.findByLabelText('Sign-in code'), {
      target: { value: '123456' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));

    expect(
      await screen.findByRole('heading', { name: 'Create your organisation' }),
    ).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Organisation name'), {
      target: { value: 'Acme Supplies' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Create organisation' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs' &&
            init?.method === 'POST' &&
            String(init.body) === JSON.stringify({ name: 'Acme Supplies' }),
        ),
      ).toBe(true),
    );

    expect(await screen.findByRole('heading', { name: 'Dashboard' })).toBeInTheDocument();
    expect(await screen.findByText('Import invoices')).toBeInTheDocument();
    expect(screen.getByText('Set organisation details')).toBeInTheDocument();
    expect(screen.getByText('Connect a mailbox or LLM')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open import' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Open settings' })).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText('Import invoices')).not.toBeInTheDocument();
    expect(window.localStorage.getItem('aran:onboarding-dismissed:org_1')).toBe('1');
  });
});
