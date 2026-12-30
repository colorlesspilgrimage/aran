import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import UnmatchedSection from '../components/UnmatchedSection';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const rows = [
  {
    id: 'unm_1',
    from_addr: 'stranger@example.com',
    to_addr: 'ap@acme.test',
    subject: 'Invoice question',
    body_text: 'Which invoice is this about?',
    message_id: '<m1@example.com>',
    in_reply_to: '',
    received_at: '2026-12-29T10:00:00Z',
    reason: 'no matching case',
    created_at: '2026-12-29T10:00:01Z',
  },
];

describe('UnmatchedSection', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('lists unmatched mail and dismisses a row', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (url, init) => {
      if (String(url) === '/api/orgs/org_1/inbound/unmatched' && (!init || !init.method || init.method === 'GET')) {
        return jsonResponse({ unmatched: rows }, 200);
      }
      if (String(url) === '/api/orgs/org_1/inbound/unmatched/unm_1' && init?.method === 'DELETE') {
        return new Response(null, { status: 204 });
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<UnmatchedSection orgId="org_1" />);
    expect(await screen.findByText('stranger@example.com')).toBeInTheDocument();
    expect(screen.getByText('Invoice question')).toBeInTheDocument();
    expect(screen.getByText('no matching case')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss' }));
    await waitFor(() =>
      expect(screen.queryByText('stranger@example.com')).not.toBeInTheDocument(),
    );
    expect(screen.getByText(/No unmatched mail/)).toBeInTheDocument();
  });

  it('shows the load error with a retry', async () => {
    const fetchMock = vi.fn<typeof fetch>(async () =>
      jsonResponse({ error: { code: 'internal', message: 'queue unavailable' } }, 500),
    );
    vi.stubGlobal('fetch', fetchMock);

    render(<UnmatchedSection orgId="org_1" />);
    expect(await screen.findByText('queue unavailable')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });
});
