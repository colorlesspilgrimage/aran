import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import NewInvoice from '../pages/NewInvoice';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function setupFetch() {
  const invoiceBodies: unknown[] = [];
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const url = String(input);
    if (url === '/api/orgs/org_1/debtors' && init?.method === 'GET') {
      return jsonResponse(
        {
          debtors: [
            { id: 'deb_1', name: 'Acme Supply', kind: 'business' },
            { id: 'deb_2', name: 'Jordan Lee', kind: 'consumer' },
          ],
        },
        200,
      );
    }
    if (url === '/api/orgs/org_1/invoices' && init?.method === 'POST') {
      invoiceBodies.push(JSON.parse(String(init.body)));
      return jsonResponse(
        {
          invoice: {
            id: 'inv_new',
            number: 'INV-1042',
            amount_cents: 125050,
            currency: 'USD',
            due_date: '2026-12-31',
            status: 'open',
            paid_cents: 0,
          },
          case: { id: 'cas_new', state: 'open' },
        },
        200,
      );
    }
    throw new Error(`unexpected fetch: ${init?.method ?? 'GET'} ${url}`);
  });
  vi.stubGlobal('fetch', fetchMock);
  return { fetchMock, invoiceBodies };
}

describe('NewInvoice', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('shows inline field errors and submits valid invoice data', async () => {
    const { fetchMock, invoiceBodies } = setupFetch();
    const onCreated = vi.fn();

    render(<NewInvoice orgId="org_1" onCreated={onCreated} onCancel={vi.fn()} />);

    await screen.findByLabelText('Debtor');

    fireEvent.click(screen.getByRole('button', { name: 'Create invoice' }));

    expect(await screen.findByText('Enter an invoice number.')).toBeInTheDocument();
    expect(screen.getByText('Choose a debtor, or add a new one.')).toBeInTheDocument();
    expect(screen.getByText('Enter an amount greater than zero.')).toBeInTheDocument();
    expect(screen.getByText('Enter the due date.')).toBeInTheDocument();

    const numberInput = screen.getByLabelText('Invoice number');
    expect(numberInput).toHaveAttribute('aria-invalid', 'true');
    expect(numberInput).toHaveFocus();
    expect(invoiceBodies).toHaveLength(0);

    fireEvent.change(screen.getByLabelText('Invoice number'), {
      target: { value: 'INV-1042' },
    });
    fireEvent.change(screen.getByLabelText('Debtor'), { target: { value: 'deb_1' } });
    fireEvent.change(screen.getByLabelText('Amount'), { target: { value: '1250.50' } });
    fireEvent.change(screen.getByLabelText('Issue date'), { target: { value: '2026-12-01' } });
    fireEvent.change(screen.getByLabelText('Due date'), { target: { value: '2026-12-31' } });
    fireEvent.change(screen.getByLabelText('Description'), {
      target: { value: 'Website build' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Create invoice' }));

    await waitFor(() => expect(onCreated).toHaveBeenCalledWith('cas_new'));
    expect(invoiceBodies).toEqual([
      {
        number: 'INV-1042',
        debtor_id: 'deb_1',
        amount_cents: 125050,
        currency: 'USD',
        issue_date: '2026-12-01',
        due_date: '2026-12-31',
        description: 'Website build',
      },
    ]);
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/invoices',
      expect.objectContaining({ method: 'POST', credentials: 'include' }),
    );
  });

  it('rejects a due date before the issue date', async () => {
    const { invoiceBodies } = setupFetch();
    const onCreated = vi.fn();

    render(<NewInvoice orgId="org_1" onCreated={onCreated} onCancel={vi.fn()} />);
    await screen.findByLabelText('Debtor');

    fireEvent.change(screen.getByLabelText('Invoice number'), {
      target: { value: 'INV-1043' },
    });
    fireEvent.change(screen.getByLabelText('Debtor'), { target: { value: 'deb_2' } });
    fireEvent.change(screen.getByLabelText('Amount'), { target: { value: '10' } });
    fireEvent.change(screen.getByLabelText('Issue date'), { target: { value: '2026-12-10' } });
    fireEvent.change(screen.getByLabelText('Due date'), { target: { value: '2026-12-01' } });

    fireEvent.click(screen.getByRole('button', { name: 'Create invoice' }));

    expect(await screen.findByText("The due date can't be before the issue date.")).toBeInTheDocument();
    expect(invoiceBodies).toHaveLength(0);
    expect(onCreated).not.toHaveBeenCalled();
  });

  it('opens the new-debtor fields when the org has no debtors yet', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url === '/api/orgs/org_1/debtors') {
        return jsonResponse({ debtors: [] }, 200);
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<NewInvoice orgId="org_1" onCreated={vi.fn()} onCancel={vi.fn()} />);

    expect(await screen.findByLabelText('Legal name')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Save debtor' })).toBeInTheDocument();
  });
});
