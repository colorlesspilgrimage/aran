import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import CaseDetail from '../pages/CaseDetail';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('CaseDetail', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('shows the money summary and transition timeline', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse(
        {
          case: {
            id: 'cas_1',
            state: 'in_contact',
            invoice_id: 'inv_1',
            debtor_id: 'deb_1',
            rung: 1,
            autonomy: 'approve_sensitive',
            next_action_at: '2026-12-31T15:00:00Z',
            opened_at: '2026-12-01T09:00:00Z',
          },
          invoice: {
            number: 'INV-1042',
            amount_cents: 125050,
            currency: 'USD',
            due_date: '2026-12-31',
            status: 'open',
            paid_cents: 25050,
          },
          transitions: [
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
          ],
        },
        200,
      ),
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
});
