import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import ImportPage from '../pages/Import';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const CSV = [
  'number,debtor_name,debtor_kind,debtor_email,amount,due_date,issue_date,description,external_ref',
  'INV-2001,Acme Ltd,business,ap@acme.test,1250.00,2027-01-15,2026-12-15,January supply,PO-88',
  'INV-2002,Globex,consumer,,c:9900,2027-01-20,2026-12-20,Small fee,',
  'INV-2003,Broken Row,business,,not-a-number,2027-01-25,2026-12-25,,',
].join('\n');

describe('ImportPage', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('requires CSV data before posting', async () => {
    const fetchMock = vi.fn<typeof fetch>();
    vi.stubGlobal('fetch', fetchMock);

    render(<ImportPage orgId="org_1" />);

    expect(screen.getByRole('heading', { name: 'Import invoices' })).toBeInTheDocument();
    expect(screen.getByText('debtor_email')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Import invoices' }));
    expect(await screen.findByText('Paste CSV data or choose a file first.')).toBeInTheDocument();
    expect(screen.getByLabelText('CSV data')).toHaveAttribute('aria-invalid', 'true');
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it('posts the CSV as text/csv and renders the report and error table', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url) === '/api/orgs/org_1/import/invoices' && init?.method === 'POST') {
        return jsonResponse(
          {
            report: {
              rows: 3,
              created: 2,
              skipped: 1,
              errors: ['Row 4: amount is not a number'],
            },
          },
          200,
        );
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<ImportPage orgId="org_1" />);
    fireEvent.change(screen.getByLabelText('CSV data'), { target: { value: CSV } });
    fireEvent.click(screen.getByRole('button', { name: 'Import invoices' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/import/invoices' && init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const call = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/api/orgs/org_1/import/invoices' && init?.method === 'POST',
    ) as [RequestInfo | URL, RequestInit];
    expect(call[1].headers).toEqual({ 'Content-Type': 'text/csv' });
    expect(call[1].body).toBe(CSV);

    expect(await screen.findByRole('heading', { name: 'Import report' })).toBeInTheDocument();
    const report = screen.getByRole('region', { name: 'Import report' });
    expect(report).toHaveTextContent('Rows read');
    expect(report).toHaveTextContent('3');
    expect(report).toHaveTextContent('Created');
    expect(report).toHaveTextContent('Skipped');
    const table = screen.getByRole('table');
    expect(table).toHaveTextContent('Row 4: amount is not a number');
    expect(screen.getByText('Import finished: 2 created, 1 skipped.')).toBeInTheDocument();
  });

  it('shows the API error and keeps the form when import fails', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse({ error: { code: 'invalid_csv', message: 'row 1: missing due_date' } }, 400),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<ImportPage orgId="org_1" />);
    fireEvent.change(screen.getByLabelText('CSV data'), {
      target: { value: 'number,debtor_name,amount\nINV-1,Acme,10.00' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Import invoices' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('row 1: missing due_date');
    expect(screen.queryByRole('heading', { name: 'Import report' })).not.toBeInTheDocument();
    expect(screen.getByLabelText('CSV data')).toHaveValue(
      'number,debtor_name,amount\nINV-1,Acme,10.00',
    );
  });

  it('posts statement payments CSV and renders the payment report', async () => {
    const PAY = 'date,amount,reference,invoice_number\n2026-12-28,1250.00,WIRE-1,INV-2001\n';
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url) === '/api/orgs/org_1/import/payments' && init?.method === 'POST') {
        return jsonResponse(
          {
            report: {
              rows: 2,
              recorded: 1,
              skipped: 1,
              errors: ['row 3: invoice INV-999 not found'],
            },
          },
          200,
        );
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<ImportPage orgId="org_1" />);
    fireEvent.change(screen.getByLabelText('Or paste rows'), { target: { value: PAY } });
    fireEvent.click(screen.getByRole('button', { name: 'Import payments' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/import/payments' && init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const call = fetchMock.mock.calls.find(
      ([url, init]) =>
        String(url) === '/api/orgs/org_1/import/payments' && init?.method === 'POST',
    ) as [RequestInfo | URL, RequestInit];
    expect(call[1].body).toBe(PAY);

    expect(await screen.findByText('Payments imported: 1 recorded, 1 skipped.')).toBeInTheDocument();
    expect(screen.getByText('Recorded')).toBeInTheDocument();
    expect(screen.getByText('row 3: invoice INV-999 not found')).toBeInTheDocument();
  });

  it('imports open invoices from Stripe and reports the counts', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url) === '/api/orgs/org_1/import/stripe' && init?.method === 'POST') {
        return jsonResponse(
          { report: { rows: 2, created: 2, skipped: 0 }, invoices: 2 },
          200,
        );
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<ImportPage orgId="org_1" />);
    fireEvent.click(screen.getByRole('button', { name: 'Import from Stripe' }));

    expect(
      await screen.findByText('Stripe returned 2 open invoices: 2 created, 0 skipped.'),
    ).toBeInTheDocument();
  });

  it('surfaces stripe_not_configured when Stripe is not set up', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse(
        { error: { code: 'stripe_not_configured', message: 'Stripe is not configured' } },
        400,
      ),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<ImportPage orgId="org_1" />);
    fireEvent.click(screen.getByRole('button', { name: 'Import from Stripe' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Stripe is not configured');
  });
});
