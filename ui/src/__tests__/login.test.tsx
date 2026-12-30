import { afterEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import Login from '../pages/Login';

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

describe('Login', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('requests a code, verifies it, and notifies the app', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url === '/api/auth/request-code') {
        return new Response(null, { status: 204 });
      }
      if (url === '/api/auth/verify') {
        return jsonResponse(
          { user: { id: 'usr_1', email: 'sam@example.com', name: 'Sam' } },
          200,
        );
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    vi.stubGlobal('fetch', fetchMock);
    const onLoggedIn = vi.fn();

    render(<Login onLoggedIn={onLoggedIn} />);

    fireEvent.change(screen.getByLabelText('Email'), {
      target: { value: 'sam@example.com' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Send sign-in code' }));

    const codeInput = await screen.findByLabelText('Sign-in code');
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/auth/request-code',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        body: JSON.stringify({ email: 'sam@example.com' }),
      }),
    );

    fireEvent.change(codeInput, { target: { value: '123456' } });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));

    await waitFor(() => expect(onLoggedIn).toHaveBeenCalledTimes(1));
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/auth/verify',
      expect.objectContaining({
        method: 'POST',
        credentials: 'include',
        body: JSON.stringify({ email: 'sam@example.com', code: '123456' }),
      }),
    );
  });

  it('shows the API error message and does not log in when verification fails', async () => {
    const fetchMock = vi.fn<typeof fetch>(async (input) => {
      const url = String(input);
      if (url === '/api/auth/request-code') {
        return new Response(null, { status: 204 });
      }
      if (url === '/api/auth/verify') {
        return jsonResponse(
          { error: { code: 'invalid_code', message: 'That code is not valid' } },
          400,
        );
      }
      throw new Error(`unexpected fetch: ${url}`);
    });
    vi.stubGlobal('fetch', fetchMock);
    const onLoggedIn = vi.fn();

    render(<Login onLoggedIn={onLoggedIn} />);

    fireEvent.change(screen.getByLabelText('Email'), {
      target: { value: 'sam@example.com' },
    });
    fireEvent.click(screen.getByRole('button', { name: 'Send sign-in code' }));

    const codeInput = await screen.findByLabelText('Sign-in code');
    fireEvent.change(codeInput, { target: { value: '000000' } });
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('That code is not valid');
    expect(onLoggedIn).not.toHaveBeenCalled();
  });
});
