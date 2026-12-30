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

function stubBase(
  handler: (url: string, method: string, init?: RequestInit) => Response | null,
) {
  const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
    const path = String(url);
    const method = init?.method ?? 'GET';
    if (path === '/api/orgs/org_1/settings' && method === 'GET') {
      return jsonResponse({
        settings: {
          org_name: 'Acme Supplies',
          org_address: '1 Main St, Springfield',
          reply_domain: 'mail.acme.test',
        },
      });
    }
    if (path === '/api/orgs/org_1/playbook' && method === 'GET') {
      return jsonResponse({ playbook: makePlaybook(), pack_reviewed: true });
    }
    const handled = handler(path, method, init);
    if (handled) return handled;
    return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function providerWrite(
  fetchMock: ReturnType<typeof vi.fn<typeof fetch>>,
  path: string,
  method: string,
) {
  const call = fetchMock.mock.calls.find(
    ([url, init]) => String(url) === path && (init?.method ?? 'GET') === method,
  );
  expect(call, `expected ${method} ${path}`).toBeTruthy();
  const [, init] = call as [RequestInfo | URL, RequestInit | undefined];
  return {
    init: init ?? {},
    body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null,
  };
}

describe('Settings surfaces', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('adds an OAuth provider only after accepting terms and never renders the secret', async () => {
    const warning = 'OAuth subscription use may violate provider terms. Confirm your plan allows it.';
    const fetchMock = stubBase((url, method, init) => {
      if (url === '/api/orgs/org_1/providers' && method === 'GET') {
        return jsonResponse({
          providers: [
            {
              provider: 'anthropic-main',
              kind: 'anthropic',
              base_url: '',
              model: 'claude-3-5',
              enabled: true,
              tos_ack_version: 0,
              has_secret: true,
              updated_at: '2026-12-01T09:00:00Z',
            },
          ],
        });
      }
      if (url === '/api/orgs/org_1/providers/notice' && method === 'GET') {
        return jsonResponse({ subscription_oauth_warning: warning });
      }
      if (url === '/api/orgs/org_1/providers/my-oauth' && method === 'PUT') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse({
          provider: {
            provider: 'my-oauth',
            kind: body.kind,
            base_url: body.base_url,
            model: body.model,
            enabled: body.enabled,
            tos_ack_version: 1,
            has_secret: true,
            updated_at: '2026-12-06T09:00:00Z',
          },
        });
      }
      return null;
    });

    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'AI providers' }));
    const panel = screen.getByRole('tabpanel');

    expect(await within(panel).findByText('anthropic-main')).toBeInTheDocument();
    expect(within(panel).getByText('Saved')).toBeInTheDocument();

    fireEvent.click(within(panel).getByRole('button', { name: 'Add provider' }));
    fireEvent.change(within(panel).getByLabelText('Provider name'), {
      target: { value: 'my-oauth' },
    });
    fireEvent.change(within(panel).getByLabelText('Kind'), {
      target: { value: 'codex_oauth' },
    });
    expect(within(panel).getByText(warning)).toBeInTheDocument();

    fireEvent.click(within(panel).getByRole('button', { name: 'Save provider' }));
    expect(
      await within(panel).findByText('Accept the provider terms to use this kind.'),
    ).toBeInTheDocument();
    expect(
      fetchMock.mock.calls.some(
        ([url, init]) => String(url).endsWith('/providers/my-oauth') && init?.method === 'PUT',
      ),
    ).toBe(false);

    fireEvent.change(within(panel).getByLabelText('API key'), {
      target: { value: 'sk-live-secret-123' },
    });
    fireEvent.click(within(panel).getByLabelText('I accept the provider terms'));
    fireEvent.click(within(panel).getByRole('button', { name: 'Save provider' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) =>
            String(url) === '/api/orgs/org_1/providers/my-oauth' && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const put = providerWrite(fetchMock, '/api/orgs/org_1/providers/my-oauth', 'PUT');
    expect(put.body).toEqual({
      kind: 'codex_oauth',
      base_url: '',
      model: '',
      api_key: 'sk-live-secret-123',
      enabled: false,
      tos_ack: true,
    });
    expect(await screen.findByText('Provider my-oauth saved.')).toBeInTheDocument();
    expect(within(panel).getByText('my-oauth')).toBeInTheDocument();
    expect(within(panel).getByText('Codex OAuth')).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('sk-live-secret-123');
    expect(screen.queryByDisplayValue('sk-live-secret-123')).not.toBeInTheDocument();
  });

  it('saves mailbox settings without echoing the secret', async () => {
    const fetchMock = stubBase((url, method, init) => {
      if (url === '/api/orgs/org_1/mail' && method === 'GET') {
        return jsonResponse({
          mail: {
            kind: 'smtp',
            address: 'billing@acme.test',
            meta: { host: 'smtp.acme.test', port: 587 },
            has_secret: true,
          },
        });
      }
      if (url === '/api/orgs/org_1/mail' && method === 'PUT') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse({
          mail: {
            kind: body.kind,
            address: body.address,
            meta: body.meta,
            has_secret: true,
          },
        });
      }
      if (url === '/api/orgs/org_1/mail/test' && method === 'POST') {
        return jsonResponse({ ok: true });
      }
      return null;
    });

    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'Mailbox' }));
    const panel = screen.getByRole('tabpanel');

    const address = await within(panel).findByLabelText('Address');
    expect(address).toHaveValue('billing@acme.test');
    expect(within(panel).getByLabelText('Metadata (JSON)')).toHaveValue(
      JSON.stringify({ host: 'smtp.acme.test', port: 587 }, null, 2),
    );

    fireEvent.change(address, { target: { value: 'ar@acme.test' } });
    fireEvent.change(within(panel).getByLabelText('Secret'), {
      target: { value: 'smtp-pass-xyz' },
    });
    fireEvent.change(within(panel).getByLabelText('Metadata (JSON)'), {
      target: { value: '{"host":"smtp.acme.test","port":465}' },
    });
    fireEvent.click(within(panel).getByRole('button', { name: 'Save mailbox' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url) === '/api/orgs/org_1/mail' && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const put = providerWrite(fetchMock, '/api/orgs/org_1/mail', 'PUT');
    expect(put.body).toEqual({
      kind: 'smtp',
      address: 'ar@acme.test',
      secret: 'smtp-pass-xyz',
      meta: { host: 'smtp.acme.test', port: 465 },
    });
    expect(await screen.findByText('Mailbox saved.')).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('smtp-pass-xyz');
    expect(screen.queryByDisplayValue('smtp-pass-xyz')).not.toBeInTheDocument();

    fireEvent.click(within(panel).getByRole('button', { name: 'Test mailbox' }));
    expect(await screen.findByText('Mailbox test passed.')).toBeInTheDocument();
  });

  it('saves discovery settings and adds a do-not-contact entry', async () => {
    const fetchMock = stubBase((url, method, init) => {
      if (url === '/api/orgs/org_1/discovery' && method === 'GET') {
        return jsonResponse({ treg: { mode: 'own_token', has_secret: true } });
      }
      if (url === '/api/orgs/org_1/discovery' && method === 'PUT') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse({
          treg: { mode: body.mode, has_secret: true },
        });
      }
      if (url === '/api/orgs/org_1/dnc' && method === 'GET') {
        return jsonResponse({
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
        });
      }
      if (url === '/api/orgs/org_1/dnc' && method === 'POST') {
        const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
        return jsonResponse({
          entry: {
            id: 'dnc_1',
            scope: body.scope,
            value_norm: body.value_norm,
            reason: body.reason,
            case_id: '',
            created_at: '2026-12-06T09:00:00Z',
          },
        });
      }
      return null;
    });

    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'Discovery' }));
    const panel = screen.getByRole('tabpanel');

    fireEvent.change(await within(panel).findByLabelText('Token'), {
      target: { value: 'treg-token-xyz' },
    });
    fireEvent.click(within(panel).getByRole('button', { name: 'Save discovery' }));
    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url) === '/api/orgs/org_1/discovery' && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const discPut = providerWrite(fetchMock, '/api/orgs/org_1/discovery', 'PUT');
    expect(discPut.body).toEqual({ mode: 'own_token', token: 'treg-token-xyz' });
    expect(await screen.findByText('Discovery settings saved.')).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('treg-token-xyz');
    expect(screen.queryByDisplayValue('treg-token-xyz')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: 'Do not contact' }));
    const dncPanel = screen.getByRole('tabpanel');

    expect(await within(dncPanel).findByText('old@acme.test')).toBeInTheDocument();
    const dncTable = within(dncPanel).getByRole('table');
    expect(within(dncTable).getByText('Opted out')).toBeInTheDocument();

    fireEvent.change(within(dncPanel).getByLabelText('Value'), {
      target: { value: 'blocked@acme.test' },
    });
    fireEvent.change(within(dncPanel).getByLabelText('Reason'), {
      target: { value: 'complaint' },
    });
    fireEvent.click(within(dncPanel).getByRole('button', { name: 'Add entry' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url) === '/api/orgs/org_1/dnc' && init?.method === 'POST',
        ),
      ).toBe(true),
    );
    const dncPost = providerWrite(fetchMock, '/api/orgs/org_1/dnc', 'POST');
    expect(dncPost.body).toEqual({
      scope: 'email',
      value_norm: 'blocked@acme.test',
      reason: 'complaint',
    });
    expect(await screen.findByText('Do-not-contact entry added.')).toBeInTheDocument();
    const updatedTable = within(dncPanel).getByRole('table');
    expect(within(updatedTable).getByText('blocked@acme.test')).toBeInTheDocument();
    expect(within(updatedTable).getByText('Complaint')).toBeInTheDocument();
  });
});
