import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, api } from '../api';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('api', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('throws ApiError with code and message from the error envelope', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      jsonResponse({ error: { code: 'unauthenticated', message: 'sign in required' } }, 401),
    );
    vi.stubGlobal('fetch', fetchMock);

    const err = await api.me().catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      code: 'unauthenticated',
      message: 'sign in required',
      status: 401,
    });
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/me',
      expect.objectContaining({ method: 'GET', credentials: 'include' }),
    );
  });

  it('falls back to the HTTP status when the error body is not JSON', async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValue(new Response('upstream exploded', { status: 502, statusText: 'Bad Gateway' }));
    vi.stubGlobal('fetch', fetchMock);

    const err = await api.listCases('org_1').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ code: 'http_502', status: 502 });
    expect((err as ApiError).message).toBe('Bad Gateway');
  });

  it('returns undefined for 204 responses and sends JSON bodies with credentials', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);

    await expect(api.requestCode('sam@example.com')).resolves.toBeUndefined();
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/auth/request-code',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: 'sam@example.com' }),
      }),
    );
  });

  it('parses JSON responses and encodes org ids and query params', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      jsonResponse({ cases: [] }, 200),
    );
    vi.stubGlobal('fetch', fetchMock);

    await expect(api.listCases('org 1', 'past_due')).resolves.toEqual({ cases: [] });
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/orgs/org%201/cases?state=past_due',
      expect.objectContaining({ method: 'GET', credentials: 'include' }),
    );
  });

  it('throws ApiError on a failed POST with envelope details', async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      jsonResponse({ error: { code: 'invalid_code', message: 'code expired' } }, 400),
    );
    vi.stubGlobal('fetch', fetchMock);

    const err = await api.verify('sam@example.com', '000000').catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ code: 'invalid_code', message: 'code expired', status: 400 });
  });
});
