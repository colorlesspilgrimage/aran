import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import SettingsPage from '../pages/Settings';

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function makePlaybook() {
  return {
    name: 'Default',
    jurisdiction: 'US',
    tone: 'firm',
    ladder: [{ level: 1, after_days: 1, template: 'reminder_1', channel: 'email' }],
    thresholds: {
      escalate_over_cents: 0,
      escalate_after_days: 60,
      write_off_after_days: 180,
      quiet_days_after_ptp: 7,
    },
    default_autonomy: 'approve_sensitive',
    daily_send_cap: 25,
    discovery_enabled: true,
    offer_settlement: true,
    invite_settlement: true,
  };
}

describe('Stripe settings', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('shows configured state without echoing stored secrets and saves replacements', async () => {
    const storedSecret = 'sk_live_saved_secret';
    const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      if (url === '/api/orgs/org_1/settings' && method === 'GET') {
        return jsonResponse({
          settings: {
            org_name: 'Acme Supplies',
            org_address: '1 Main St, Springfield',
            reply_domain: 'mail.acme.test',
            compliance_ack: 'v1',
            stripe_secret_key: storedSecret,
          },
        });
      }
      if (url === '/api/orgs/org_1/settings' && method === 'PUT') {
        const body = JSON.parse(String(init?.body)) as Record<string, string>;
        return jsonResponse({ settings: body });
      }
      if (url === '/api/orgs/org_1/playbook' && method === 'GET') {
        return jsonResponse({ playbook: makePlaybook(), pack_reviewed: true });
      }
      return jsonResponse({ error: { code: 'not_found', message: 'unexpected' } }, 404);
    });
    vi.stubGlobal('fetch', fetchMock);

    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'Automation' }));
    expect(screen.getByRole('heading', { name: 'Payments (Stripe)' })).toBeInTheDocument();

    const secretInput = screen.getByLabelText('Stripe secret key') as HTMLInputElement;
    const webhookInput = screen.getByLabelText('Stripe webhook secret') as HTMLInputElement;
    expect(secretInput).toHaveAttribute('type', 'password');
    expect(webhookInput).toHaveAttribute('type', 'password');
    expect(secretInput).toHaveValue('');
    expect(webhookInput).toHaveValue('');
    expect(document.body.textContent).not.toContain(storedSecret);

    const secretField = secretInput.closest('.field') as HTMLElement;
    const webhookField = webhookInput.closest('.field') as HTMLElement;
    expect(within(secretField).getByText('Configured')).toBeInTheDocument();
    expect(within(webhookField).getByText('Not configured')).toBeInTheDocument();

    fireEvent.change(secretInput, { target: { value: 'sk_live_new_secret' } });
    fireEvent.change(webhookInput, { target: { value: 'whsec_new_secret' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save Stripe settings' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url) === '/api/orgs/org_1/settings' && init?.method === 'PUT',
        ),
      ).toBe(true),
    );

    const putCall = fetchMock.mock.calls.find(
      ([url, init]) => String(url) === '/api/orgs/org_1/settings' && init?.method === 'PUT',
    );
    const [, putInit] = putCall as [RequestInfo | URL, RequestInit | undefined];
    const body = JSON.parse(String(putInit?.body)) as Record<string, string>;
    expect(body).toEqual({
      org_name: 'Acme Supplies',
      org_address: '1 Main St, Springfield',
      reply_domain: 'mail.acme.test',
      compliance_ack: 'v1',
      stripe_secret_key: 'sk_live_new_secret',
      stripe_webhook_secret: 'whsec_new_secret',
    });

    expect(await screen.findByText('Stripe settings saved.')).toBeInTheDocument();
    expect(secretInput).toHaveValue('');
    expect(webhookInput).toHaveValue('');
    expect(document.body.textContent).not.toContain('sk_live_new_secret');
    expect(document.body.textContent).not.toContain('whsec_new_secret');
    expect(within(secretField).getByText('Configured')).toBeInTheDocument();
    expect(within(webhookField).getByText('Configured')).toBeInTheDocument();
  });
});
