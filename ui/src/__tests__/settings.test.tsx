import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import SettingsPage from '../pages/Settings';

function jsonResponse(body: unknown, status: number): Response {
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
    ladder: [
      { level: 1, after_days: 1, template: 'reminder_1', channel: 'email' },
      { level: 2, after_days: 7, template: 'reminder_2', channel: 'email' },
    ],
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
    quiet_hours: { start: '21:00', end: '08:00' },
  };
}

const baseSettings = {
  org_name: 'Acme Supplies',
  org_address: '1 Main St, Springfield',
  reply_domain: 'mail.acme.test',
  compliance_ack: 'v1',
};

function stubApi(options: { packReviewed?: boolean } = {}) {
  const playbook = makePlaybook();
  const settings = { ...baseSettings };
  const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
    const path = String(url);
    const method = init?.method ?? 'GET';
    if (path === '/api/orgs/org_1/playbook' && method === 'GET') {
      return jsonResponse({ playbook, pack_reviewed: options.packReviewed === true }, 200);
    }
    if (path === '/api/orgs/org_1/playbook' && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as Record<string, unknown>;
      return jsonResponse({ playbook: body }, 200);
    }
    if (path === '/api/orgs/org_1/settings' && method === 'GET') {
      return jsonResponse({ settings }, 200);
    }
    if (path === '/api/orgs/org_1/settings' && method === 'PUT') {
      const body = JSON.parse(String(init?.body)) as Record<string, string>;
      return jsonResponse({ settings: body }, 200);
    }
    return jsonResponse({ error: { code: 'not_found', message: 'unexpected request' } }, 404);
  });
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function writeCall(fetchMock: ReturnType<typeof vi.fn<typeof fetch>>, path: string) {
  const call = fetchMock.mock.calls.find(
    ([url, init]) => String(url) === path && (init?.method ?? 'GET') !== 'GET',
  );
  expect(call, `expected a write to ${path}`).toBeTruthy();
  const [, init] = call as [RequestInfo | URL, RequestInit | undefined];
  return { init: init ?? {}, body: JSON.parse(String(init?.body)) as Record<string, unknown> };
}

describe('SettingsPage', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('saves organization settings with the expected keys', async () => {
    const fetchMock = stubApi();
    const { container } = render(<SettingsPage orgId="org_1" />);

    expect(await screen.findByRole('heading', { name: 'Organization details' })).toBeInTheDocument();
    expect(screen.getByLabelText('Organization name')).toHaveValue('Acme Supplies');
    expect(screen.getByLabelText('Address')).toHaveValue('1 Main St, Springfield');
    expect(screen.getByLabelText('Reply domain')).toHaveValue('mail.acme.test');

    fireEvent.change(screen.getByLabelText('Organization name'), {
      target: { value: 'Acme Supply Co' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Save organization' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url).endsWith('/settings') && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const put = writeCall(fetchMock, '/api/orgs/org_1/settings');
    expect(put.init.method).toBe('PUT');
    expect(put.body).toEqual({
      org_name: 'Acme Supply Co',
      org_address: '1 Main St, Springfield',
      reply_domain: 'mail.acme.test',
      compliance_ack: 'v1',
    });
    expect(await screen.findByText('Organization settings saved.')).toBeInTheDocument();

    // Arrow keys move between tabs.
    const orgTab = screen.getByRole('tab', { name: 'Organization' });
    expect(orgTab).toHaveAttribute('aria-selected', 'true');
    fireEvent.keyDown(orgTab, { key: 'ArrowRight' });
    expect(screen.getByRole('tab', { name: 'Playbook' })).toHaveAttribute('aria-selected', 'true');
    expect(container.querySelector('#panel-playbook')).toBeInTheDocument();
  });

  it('validates the organization form before saving', async () => {
    const fetchMock = stubApi();
    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.change(screen.getByLabelText('Organization name'), { target: { value: '   ' } });
    fireEvent.change(screen.getByLabelText('Reply domain'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save organization' }));

    expect(await screen.findByText('Enter the organization name.')).toBeInTheDocument();
    expect(screen.getByText('Enter the reply domain.')).toBeInTheDocument();
    expect(screen.getByLabelText('Organization name')).toHaveAttribute('aria-invalid', 'true');
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false);
  });

  it('shows the pack warning and saves ladder, thresholds, and tone edits', async () => {
    const fetchMock = stubApi({ packReviewed: false });
    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'Playbook' }));
    expect(screen.getByText('Pack not reviewed')).toBeInTheDocument();
    expect(screen.getByText(/have not been reviewed|has not been\s+reviewed/)).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Tone'), { target: { value: 'friendly' } });
    fireEvent.change(screen.getByLabelText('Level 1 days after due'), {
      target: { value: '3' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Add rung' }));
    expect(screen.getByLabelText('Level 3 days after due')).toHaveValue(14);
    expect(screen.getByLabelText('Level 3 template')).toHaveValue('reminder_3');
    fireEvent.change(screen.getByLabelText('Level 3 template'), {
      target: { value: 'reminder_3_final' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Remove level 2' }));
    expect(screen.queryByLabelText('Level 2 template')).toHaveValue('reminder_3_final');

    fireEvent.change(screen.getByLabelText('Escalate over'), { target: { value: '2500.50' } });
    fireEvent.change(screen.getByLabelText('Escalate after days'), { target: { value: '45' } });
    fireEvent.change(screen.getByLabelText('Write off after days'), { target: { value: '200' } });
    fireEvent.change(screen.getByLabelText('Quiet days after broken promise'), {
      target: { value: '10' },
    });

    fireEvent.click(screen.getByRole('button', { name: 'Save playbook' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url).endsWith('/playbook') && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const put = writeCall(fetchMock, '/api/orgs/org_1/playbook');
    expect(put.init.method).toBe('PUT');
    expect(put.body).toEqual({
      name: 'Default',
      jurisdiction: 'US',
      tone: 'friendly',
      ladder: [
        { level: 1, after_days: 3, template: 'reminder_1', channel: 'email' },
        { level: 2, after_days: 14, template: 'reminder_3_final', channel: 'email' },
      ],
      thresholds: {
        escalate_over_cents: 250050,
        escalate_after_days: 45,
        write_off_after_days: 200,
        quiet_days_after_ptp: 10,
      },
      default_autonomy: 'approve_sensitive',
      daily_send_cap: 25,
      discovery_enabled: true,
      offer_settlement: true,
      invite_settlement: true,
      quiet_hours: { start: '21:00', end: '08:00' },
    });
    expect(await screen.findByText('Playbook saved.')).toBeInTheDocument();
  });

  it('reports playbook validation errors without saving', async () => {
    const fetchMock = stubApi({ packReviewed: true });
    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'Playbook' }));
    fireEvent.change(screen.getByLabelText('Daily send cap'), { target: { value: '' } });
    fireEvent.change(screen.getByLabelText('Level 1 template'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save playbook' }));

    expect(await screen.findByText('Enter a daily send cap of 1 or more.')).toBeInTheDocument();
    expect(screen.getByText('Enter a template id.')).toBeInTheDocument();
    expect(screen.getByLabelText('Daily send cap')).toHaveAttribute('aria-invalid', 'true');
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'PUT')).toBe(false);
  });

  it('saves automation toggles through the playbook endpoint', async () => {
    const fetchMock = stubApi();
    render(<SettingsPage orgId="org_1" />);
    await screen.findByRole('heading', { name: 'Organization details' });

    fireEvent.click(screen.getByRole('tab', { name: 'Automation' }));
    const discovery = screen.getByLabelText('Search for debtor contacts');
    expect(discovery).toBeChecked();
    fireEvent.click(discovery);
    fireEvent.click(screen.getByLabelText('Offer a settlement'));
    expect(screen.getByLabelText('Accept settlement proposals')).toBeChecked();

    fireEvent.click(screen.getByRole('button', { name: 'Save automation' }));

    await waitFor(() =>
      expect(
        fetchMock.mock.calls.some(
          ([url, init]) => String(url).endsWith('/playbook') && init?.method === 'PUT',
        ),
      ).toBe(true),
    );
    const put = writeCall(fetchMock, '/api/orgs/org_1/playbook');
    expect(put.body).toMatchObject({
      discovery_enabled: false,
      offer_settlement: false,
      invite_settlement: true,
      tone: 'firm',
      daily_send_cap: 25,
    });
    expect(await screen.findByText('Playbook saved.')).toBeInTheDocument();
  });

  it('shows an error with retry when settings cannot load', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockImplementation(async () =>
        jsonResponse({ error: { code: 'forbidden', message: 'not a member of this org' } }, 403),
      );
    vi.stubGlobal('fetch', fetchMock);

    render(<SettingsPage orgId="org_1" />);

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('not a member of this org');
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(4));
  });
});
