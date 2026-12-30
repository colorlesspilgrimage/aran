import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import AcceptInvite from '../pages/AcceptInvite';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('AcceptInvite', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('posts the token and reports the joined org', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      if (String(url) === '/api/invites/tok_123/accept' && init?.method === 'POST') {
        return jsonResponse({ membership: { org_id: 'org_9', role: 'approver' } }, 200);
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);
    const onAccepted = vi.fn();

    render(<AcceptInvite token="tok_123" onAccepted={onAccepted} onSkip={vi.fn()} />);
    fireEvent.click(screen.getByRole('button', { name: 'Accept invite' }));

    await waitFor(() => expect(onAccepted).toHaveBeenCalledWith('org_9'));
  });

  it('shows the API error for an expired invite and keeps the user on the page', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse({ error: { code: 'invite_expired', message: 'invite expired' } }, 410),
    );
    vi.stubGlobal('fetch', fetchMock);
    const onAccepted = vi.fn();

    render(<AcceptInvite token="tok_old" onAccepted={onAccepted} onSkip={vi.fn()} />);
    fireEvent.click(screen.getByRole('button', { name: 'Accept invite' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('invite expired');
    expect(onAccepted).not.toHaveBeenCalled();
  });

  it('lets the user skip the invitation', () => {
    const onSkip = vi.fn();
    render(<AcceptInvite token="tok_123" onAccepted={vi.fn()} onSkip={onSkip} />);
    fireEvent.click(screen.getByRole('button', { name: 'Not now' }));
    expect(onSkip).toHaveBeenCalled();
  });
});
