import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import CaseDetail from '../pages/CaseDetail';

function jsonResponse(body: unknown, status: number): Response {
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
  next_action_at: '2026-12-31T15:00:00Z',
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

const baseTransitions = [
  {
    id: 'trn_1',
    from_state: 'open',
    to_state: 'past_due',
    event: 'due_date_passed',
    actor: 'system',
    reason: 'Due date passed with no payment',
    at: '2026-12-02T09:00:00Z',
  },
  {
    id: 'trn_2',
    from_state: 'past_due',
    to_state: 'in_contact',
    event: 'human_reply',
    actor: 'agent',
    reason: 'Debtor replied asking for a copy of the invoice',
    at: '2026-12-03T14:30:00Z',
  },
];

function detailWith(overrides: Record<string, unknown> = {}) {
  return {
    case: baseCase,
    invoice: baseInvoice,
    transitions: baseTransitions,
    messages: [],
    contacts: [],
    payments: [],
    approvals: [],
    ptps: [],
    settlements: [],
    disputes: [],
    legal_docs: [],
    ...overrides,
  };
}

const fullDetail = detailWith({
  messages: [
    {
      id: 'msg_2',
      direction: 'inbound',
      subject: 'Re: Invoice INV-1042',
      body_text: 'We will pay next week.',
      status: 'received',
      at: '2026-12-03T14:30:00Z',
      contact_id: 'con_1',
    },
    {
      id: 'msg_1',
      direction: 'outbound',
      subject: 'Invoice INV-1042 is past due',
      body_text: 'Please pay the remaining balance.',
      status: 'delivered',
      at: '2026-12-02T10:00:00Z',
      contact_id: 'con_1',
    },
  ],
  contacts: [
    {
      id: 'con_1',
      debtor_id: 'deb_1',
      kind: 'email',
      value: 'ap@acme.test',
      role: 'Accounts payable',
      source: 'manual',
      verification: 'valid',
      confidence: 0.95,
      is_primary: true,
    },
    {
      id: 'con_2',
      debtor_id: 'deb_1',
      kind: 'phone',
      value: '+1 555 0100',
      role: '',
      source: 'import',
      verification: 'unchecked',
      confidence: 0,
      is_primary: false,
    },
  ],
  payments: [
    {
      id: 'pay_1',
      invoice_id: 'inv_1',
      amount_cents: 25050,
      paid_at: '2026-12-05T12:00:00Z',
      method: 'bank_transfer',
      reference: 'WIRE-88',
    },
  ],
  approvals: [
    {
      id: 'appr_1',
      case_id: 'cas_1',
      kind: 'write_off',
      state: 'pending',
      recommendation: 'Write off the remaining balance after 180 days.',
      payload: { amount_cents: 125050 },
      created_at: '2026-12-10T09:00:00Z',
    },
  ],
  ptps: [{ id: 'ptp_1', amount_cents: 50000, due_date: '2026-12-20', state: 'open' }],
});

function requestOf(fetchMock: ReturnType<typeof vi.fn<typeof fetch>>, fragment: string) {
  const call = fetchMock.mock.calls.find(([url, init]) => {
    const method = init?.method ?? 'GET';
    return String(url).includes(fragment) && method !== 'GET';
  });
  expect(call, `expected a non-GET request to ${fragment}`).toBeTruthy();
  const [url, init] = call as [RequestInfo | URL, RequestInit | undefined];
  return {
    url: String(url),
    init: init ?? {},
    body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null,
  };
}

describe('CaseDetail', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('shows the money summary and transition timeline', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse(detailWith(), 200),
    );
    vi.stubGlobal('fetch', fetchMock);
    const onBack = vi.fn();

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={onBack} />);

    expect(await screen.findByRole('heading', { name: 'Invoice INV-1042' })).toBeInTheDocument();
    expect(screen.getByText('Outstanding')).toBeInTheDocument();
    expect(screen.getByText('$1,000.00')).toBeInTheDocument();
    expect(screen.getByText('$1,250.50')).toBeInTheDocument();
    expect(screen.getByText('$250.50')).toBeInTheDocument();

    expect(screen.getByText('due date passed')).toBeInTheDocument();
    expect(screen.getByText('human reply')).toBeInTheDocument();
    expect(screen.getByText('Due date passed with no payment')).toBeInTheDocument();
    expect(
      screen.getByText('Debtor replied asking for a copy of the invoice'),
    ).toBeInTheDocument();
    expect(screen.getByText('by agent')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Back to cases' }));
    expect(onBack).toHaveBeenCalledTimes(1);
  });

  it('shows the API error message when a case cannot be loaded', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse({ error: { code: 'not_found', message: 'case not found' } }, 404),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_missing" onBack={vi.fn()} />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('case not found');
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });

  it('renders the thread in order with distinct directions, contacts, payments, and approvals', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse(fullDetail, 200),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    expect(screen.getByRole('heading', { name: 'Thread' })).toBeInTheDocument();
    const directions = screen.getAllByText(/^(To debtor|From debtor)$/);
    expect(directions.map((el) => el.textContent)).toEqual(['To debtor', 'From debtor']);
    expect(screen.getByText('Invoice INV-1042 is past due')).toBeInTheDocument();
    expect(screen.getByText('Please pay the remaining balance.')).toBeInTheDocument();
    expect(screen.getByText('Delivered')).toBeInTheDocument();
    expect(screen.getByText('Received')).toBeInTheDocument();

    const table = screen.getByRole('table');
    expect(within(table).getByText('$250.50')).toBeInTheDocument();
    expect(within(table).getByText('Bank transfer')).toBeInTheDocument();
    expect(within(table).getByText('WIRE-88')).toBeInTheDocument();

    expect(screen.getByText('ap@acme.test')).toBeInTheDocument();
    expect(screen.getByText('Valid')).toBeInTheDocument();
    expect(screen.getByText('Primary')).toBeInTheDocument();
    expect(screen.getByText('Unchecked')).toBeInTheDocument();
    expect(screen.getByText('Accounts payable', { exact: false })).toBeInTheDocument();

    expect(screen.getByText('write off')).toBeInTheDocument();
    expect(screen.getByText('Pending')).toBeInTheDocument();
    expect(
      screen.getByText('Write off the remaining balance after 180 days.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Approve' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Refuse' })).toBeInTheDocument();

    expect(screen.getByText('Promises to pay')).toBeInTheDocument();
    expect(screen.getByText('Due Dec 20, 2026')).toBeInTheDocument();
  });

  it('validates the payment form and posts the amount in cents', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url).endsWith('/payments') && init?.method === 'POST') {
        return jsonResponse(
          {
            payment: {
              id: 'pay_2',
              invoice_id: 'inv_1',
              amount_cents: 25075,
              paid_at: '2026-12-20T00:00:00Z',
              method: 'check',
              reference: 'Check 1042',
            },
            invoice: { ...baseInvoice, paid_cents: 50125 },
            case: baseCase,
            transition: null,
          },
          200,
        );
      }
      return jsonResponse(fullDetail, 200);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    fireEvent.click(screen.getByRole('button', { name: 'Record payment' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save payment' }));

    expect(await screen.findByText('Enter an amount greater than zero.')).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.some(([, init]) => init?.method === 'POST'),
    ).toBe(false);

    fireEvent.change(screen.getByLabelText('Amount'), { target: { value: '250.75' } });
    fireEvent.change(screen.getByLabelText('Paid on'), { target: { value: '2026-12-20' } });
    fireEvent.change(screen.getByLabelText('Method'), { target: { value: 'check' } });
    fireEvent.change(screen.getByLabelText('Reference'), { target: { value: 'Check 1042' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save payment' }));

    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(true),
    );
    const post = requestOf(fetchMock, '/api/orgs/org_1/cases/cas_1/payments');
    expect(post.url).toBe('/api/orgs/org_1/cases/cas_1/payments');
    expect(post.init.method).toBe('POST');
    expect(post.body).toEqual({
      amount_cents: 25075,
      paid_at: '2026-12-20T00:00:00Z',
      method: 'check',
      reference: 'Check 1042',
    });
    expect(await screen.findByText('Payment of $250.75 recorded.')).toBeInTheDocument();
  });

  it('approves an approval through the decide endpoint', async () => {
    const approved = {
      id: 'appr_1',
      case_id: 'cas_1',
      kind: 'write_off',
      state: 'approved',
      recommendation: 'Write off the remaining balance after 180 days.',
      payload: { amount_cents: 125050 },
      created_at: '2026-12-10T09:00:00Z',
    };
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url).includes('/decide') && init?.method === 'POST') {
        return jsonResponse({ approval: approved }, 200);
      }
      return jsonResponse(fullDetail, 200);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    fireEvent.click(screen.getByRole('button', { name: 'Approve' }));

    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(true),
    );
    const post = requestOf(fetchMock, '/api/orgs/org_1/approvals/appr_1/decide');
    expect(post.url).toBe('/api/orgs/org_1/approvals/appr_1/decide');
    expect(post.init.method).toBe('POST');
    expect(post.body).toEqual({ state: 'approved', note: '' });
    expect(await screen.findByText('Approval approved.')).toBeInTheDocument();
  });

  it('runs the case now and summarises the report', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url).endsWith('/run') && init?.method === 'POST') {
        return jsonResponse({ report: { jobs: 1, reminders: 2, sent: 1 } }, 200);
      }
      return jsonResponse(fullDetail, 200);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    fireEvent.click(screen.getByRole('button', { name: 'Run agent now' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/cases/cas_1/run' && init?.method === 'POST',
        ),
      ).toBe(true),
    );
    expect(await screen.findByText('Run finished: 2 reminders, 1 message sent.')).toBeInTheDocument();
  });

  it('adds a contact for the debtor', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url).endsWith('/contacts') && init?.method === 'POST') {
        return jsonResponse(
          {
            contact: {
              id: 'con_3',
              debtor_id: 'deb_1',
              kind: 'email',
              value: 'billing@acme.test',
              role: 'Billing',
              source: 'manual',
              verification: 'unchecked',
              confidence: 0,
              is_primary: false,
            },
          },
          200,
        );
      }
      return jsonResponse(fullDetail, 200);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    fireEvent.click(screen.getByRole('button', { name: 'Add contact' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save contact' }));
    expect(await screen.findByText('Enter the contact value.')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Contact value'), {
      target: { value: 'billing@acme.test' },
    });
    fireEvent.change(screen.getByLabelText('Role'), { target: { value: 'Billing' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save contact' }));

    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(true),
    );
    const post = requestOf(fetchMock, '/api/orgs/org_1/debtors/deb_1/contacts');
    expect(post.init.method).toBe('POST');
    expect(post.body).toEqual({
      kind: 'email',
      value: 'billing@acme.test',
      role: 'Billing',
      source: 'manual',
    });
    expect(await screen.findByText('Contact added.')).toBeInTheDocument();
  });

  it('writes a message to the case thread', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url).endsWith('/messages') && init?.method === 'POST') {
        return jsonResponse(
          {
            message: {
              id: 'msg_3',
              direction: 'outbound',
              subject: 'Updated statement',
              body_text: 'Attached is the statement you asked for.',
              status: 'draft',
              at: '2026-12-06T09:00:00Z',
            },
          },
          200,
        );
      }
      return jsonResponse(fullDetail, 200);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<CaseDetail orgId="org_1" caseId="cas_1" onBack={vi.fn()} />);
    await screen.findByRole('heading', { name: 'Invoice INV-1042' });

    fireEvent.click(screen.getByRole('button', { name: 'Write message' }));
    fireEvent.click(screen.getByRole('button', { name: 'Send message' }));
    expect(await screen.findByText('Enter a subject.')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Subject'), {
      target: { value: 'Updated statement' },
    });
    fireEvent.change(screen.getByLabelText('Message'), {
      target: { value: 'Attached is the statement you asked for.' },
    });
    fireEvent.change(screen.getByLabelText('Send to'), { target: { value: 'con_1' } });
    fireEvent.click(screen.getByRole('button', { name: 'Send message' }));

    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(true),
    );
    const post = requestOf(fetchMock, '/api/orgs/org_1/cases/cas_1/messages');
    expect(post.init.method).toBe('POST');
    expect(post.body).toEqual({
      subject: 'Updated statement',
      body: 'Attached is the statement you asked for.',
      contact_id: 'con_1',
    });
    expect(await screen.findByText('Message added to the thread.')).toBeInTheDocument();
  });
});
