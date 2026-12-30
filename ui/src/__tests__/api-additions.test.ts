import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api } from '../api';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('api additions', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('posts a payment body as JSON and exposes the error envelope', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse({ error: { code: 'invalid_amount', message: 'amount must be positive' } }, 422),
    );
    vi.stubGlobal('fetch', fetchMock);

    const body = {
      amount_cents: 25075,
      paid_at: '2026-12-20T00:00:00Z',
      method: 'check',
      reference: '1042',
    };
    const err = await api
      .recordPayment('org 1', 'cas/1', body)
      .catch((e: unknown) => e);

    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      code: 'invalid_amount',
      message: 'amount must be positive',
      status: 422,
    });
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org%201/cases/cas%2F1/payments',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      }),
    );
  });

  it('sends CSV as raw text with text/csv content type and throws on envelope errors', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async () =>
      jsonResponse({ error: { code: 'invalid_csv', message: 'header row is missing amount' } }, 400),
    );
    vi.stubGlobal('fetch', fetchMock);

    const csv = 'number,debtor_name\nINV-1,Acme';
    const err = await api.importInvoices('org_1', csv).catch((e: unknown) => e);

    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ code: 'invalid_csv', status: 400 });
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/import/invoices',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'text/csv' },
        body: csv,
      }),
    );
  });

  it('uses the expected paths and methods for the org endpoints', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockImplementation(async (url, init) => {
      const method = init?.method ?? 'GET';
      if (String(url).endsWith('/metrics')) {
        return jsonResponse({ metrics: { invoices_total: 1 }, aging: [] }, 200);
      }
      if (String(url).endsWith('/engine/tick') && method === 'POST') {
        return jsonResponse({ report: { jobs: 1 } }, 200);
      }
      if (String(url).includes('/approvals?')) {
        return jsonResponse({ approvals: [] }, 200);
      }
      if (String(url).endsWith('/decide') && method === 'POST') {
        return jsonResponse({ approval: { id: 'appr_1', state: 'refused' } }, 200);
      }
      if (String(url).endsWith('/playbook') && method === 'PUT') {
        return jsonResponse({ playbook: {} }, 200);
      }
      if (String(url).endsWith('/settings') && method === 'PUT') {
        return jsonResponse({ settings: { org_name: 'Acme' } }, 200);
      }
      if (String(url).endsWith('/engine/tick') || method === 'POST') {
        return jsonResponse({}, 200);
      }
      return jsonResponse({}, 200);
    });
    vi.stubGlobal('fetch', fetchMock);

    await expect(api.getMetrics('org_1')).resolves.toMatchObject({
      metrics: { invoices_total: 1 },
    });
    await expect(api.engineTick('org_1')).resolves.toEqual({ report: { jobs: 1 } });
    await expect(api.listApprovals('org_1', 'pending')).resolves.toEqual({ approvals: [] });
    await expect(
      api.decideApproval('org_1', 'appr_1', { state: 'refused', note: 'not owed' }),
    ).resolves.toMatchObject({ approval: { state: 'refused' } });
    await expect(api.savePlaybook('org_1', { name: 'Default' } as never)).resolves.toBeDefined();
    await expect(api.saveSettings('org_1', { org_name: 'Acme' })).resolves.toEqual({
      settings: { org_name: 'Acme' },
    });
    await api.runCase('org_1', 'cas_1');
    await api.addContact('org_1', 'deb_1', { kind: 'email', value: 'a@b.test', role: '' });
    await api.sendMessage('org_1', 'cas_1', { subject: 'Hi', body: 'Please pay' });

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/metrics',
      expect.objectContaining({ method: 'GET' }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/engine/tick',
      expect.objectContaining({ method: 'POST' }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/approvals?state=pending',
      expect.objectContaining({ method: 'GET' }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/approvals/appr_1/decide',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ state: 'refused', note: 'not owed' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/playbook',
      expect.objectContaining({ method: 'PUT' }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/settings',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ org_name: 'Acme' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/cases/cas_1/run',
      expect.objectContaining({ method: 'POST' }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/debtors/deb_1/contacts',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ kind: 'email', value: 'a@b.test', role: '' }),
      }),
    );
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org_1/cases/cas_1/messages',
      expect.objectContaining({
        method: 'POST',
        body: JSON.stringify({ subject: 'Hi', body: 'Please pay' }),
      }),
    );
  });
});
