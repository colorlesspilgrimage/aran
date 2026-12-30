import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import ApprovalsPanel from '../components/ApprovalsPanel';
import PaymentsPanel from '../components/PaymentsPanel';
import DncSection from '../components/DncSection';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const pendingApproval = {
  id: 'appr_1',
  case_id: 'cas_1',
  kind: 'write_off',
  state: 'pending',
  recommendation: 'Write off the remaining balance after 180 days.',
  payload: { amount_cents: 100000 },
  created_at: '2026-12-10T09:00:00Z',
};

const invoice = {
  number: 'INV-1042',
  amount_cents: 125050,
  currency: 'USD',
  due_date: '2026-12-31',
  status: 'open',
  paid_cents: 25050,
};

describe('Approval email links', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('posts notify and shows the sent confirmation inline', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      if (
        String(input) === '/api/orgs/org_1/approvals/appr_1/notify' &&
        init?.method === 'POST'
      ) {
        return jsonResponse({ sent: true, to: 'owner@acme.test' }, 200);
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(
      <ApprovalsPanel orgId="org_1" approvals={[pendingApproval]} currency="USD" onChanged={vi.fn()} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Email approval link' }));
    fireEvent.change(screen.getByLabelText('Email address'), {
      target: { value: 'owner@acme.test' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Send approval link' }));

    expect(await screen.findByText('Approval link sent to owner@acme.test.')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/approvals/appr_1/notify',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        body: JSON.stringify({ to: 'owner@acme.test' }),
      }),
    );
  });

  it('shows the 503 mail unavailable error inline', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({ error: { code: 'mail_unavailable' } }, 503),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(
      <ApprovalsPanel orgId="org_1" approvals={[pendingApproval]} currency="USD" onChanged={vi.fn()} />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Email approval link' }));
    fireEvent.change(screen.getByLabelText('Email address'), {
      target: { value: 'owner@acme.test' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Send approval link' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/Mail is not available/);
    expect(alert).toHaveTextContent(/Settings/);
  });
});

describe('Payment links', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('posts the outstanding amount and renders the returned URL with a copy button', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      if (
        String(input) === '/api/orgs/org_1/cases/cas_1/payment-link' &&
        init?.method === 'POST'
      ) {
        return jsonResponse(
          {
            link: {
              id: 'pl_1',
              url: 'https://pay.example/pl_1',
              amount_cents: 100000,
            },
          },
          201,
        );
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(
      <PaymentsPanel
        orgId="org_1"
        caseId="cas_1"
        invoice={invoice}
        payments={[]}
        onChanged={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Create payment link' }));

    expect(await screen.findByText('https://pay.example/pl_1')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/cases/cas_1/payment-link',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ amount_cents: 100000 }),
      }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Copy link' }));
    expect(await screen.findByText('Link copied.')).toBeInTheDocument();
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('https://pay.example/pl_1'));
  });

  it('shows a Settings hint when Stripe is not configured', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({ error: { code: 'stripe_not_configured' } }, 400),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(
      <PaymentsPanel
        orgId="org_1"
        caseId="cas_1"
        invoice={invoice}
        payments={[]}
        onChanged={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Create payment link' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/Stripe is not configured/);
    expect(alert).toHaveTextContent(/Settings/);
  });
});

describe('Do not contact list', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('lists entries and adds a new one with scope, value, and reason', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url === '/api/orgs/org_1/dnc' && method === 'GET') {
        return jsonResponse(
          {
            entries: [
              {
                id: 'dnc_0',
                scope: 'email',
                value_norm: 'old@acme.test',
                reason: 'opt_out',
                case_id: 'cas_1',
                created_at: '2026-12-01T09:00:00Z',
              },
            ],
          },
          200,
        );
      }
      if (url === '/api/orgs/org_1/dnc' && method === 'POST') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse(
          {
            entry: {
              id: 'dnc_1',
              scope: body.scope,
              value_norm: body.value_norm,
              reason: body.reason,
              case_id: '',
              created_at: '2026-12-06T09:00:00Z',
            },
          },
          201,
        );
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<DncSection orgId="org_1" />);

    expect(await screen.findByText('old@acme.test')).toBeInTheDocument();
    const table = screen.getByRole('table');
    expect(within(table).getByText('Opted out')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Scope'), { target: { value: 'phone' } });
    fireEvent.change(screen.getByLabelText('Value'), {
      target: { value: '+1 555 0100' },
    });
    fireEvent.change(screen.getByLabelText('Reason'), { target: { value: 'complaint' } });
    fireEvent.click(screen.getByRole('button', { name: 'Add entry' }));

    expect(await screen.findByText('Do-not-contact entry added.')).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/dnc',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({
          scope: 'phone',
          value_norm: '+1 555 0100',
          reason: 'complaint',
        }),
      }),
    );
    expect(screen.getByText('+1 555 0100')).toBeInTheDocument();
    const updatedTable = screen.getByRole('table');
    expect(within(updatedTable).getByText('Complaint')).toBeInTheDocument();
  });
});
