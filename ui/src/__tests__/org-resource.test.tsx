import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useOrgResource } from '../hooks/useOrgResource';
import ResourceState from '../components/ResourceState';

function Probe({
  resourceKey = 'org_1',
  loader,
}: {
  resourceKey?: string | null;
  loader: () => Promise<string[]>;
}) {
  const resource = useOrgResource<string[]>(resourceKey, loader);
  return (
    <div>
      <span data-testid="state">
        {resource.loading
          ? 'loading'
          : resource.error
            ? `error:${resource.error}`
            : `data:${(resource.data ?? []).join(',')}`}
      </span>
      <button type="button" onClick={resource.reload}>
        Reload
      </button>
    </div>
  );
}

describe('useOrgResource', () => {
  it('starts loading and renders empty success data', async () => {
    const loader = vi.fn(async () => [] as string[]);
    render(<Probe loader={loader} />);

    expect(screen.getByTestId('state')).toHaveTextContent('loading');
    await waitFor(() => expect(screen.getByTestId('state')).toHaveTextContent('data:'));
    expect(loader).toHaveBeenCalledTimes(1);
  });

  it('renders success data', async () => {
    const loader = vi.fn(async () => ['one', 'two']);
    render(<Probe loader={loader} />);

    await waitFor(() =>
      expect(screen.getByTestId('state')).toHaveTextContent('data:one,two'),
    );
  });

  it('shows an error and retries on reload', async () => {
    const loader = vi
      .fn<() => Promise<string[]>>()
      .mockRejectedValueOnce(new Error('boom'))
      .mockResolvedValueOnce(['recovered']);
    render(<Probe loader={loader} />);

    await waitFor(() =>
      expect(screen.getByTestId('state')).toHaveTextContent('error:boom'),
    );
    fireEvent.click(screen.getByRole('button', { name: 'Reload' }));

    await waitFor(() =>
      expect(screen.getByTestId('state')).toHaveTextContent('data:recovered'),
    );
    expect(loader).toHaveBeenCalledTimes(2);
  });

  it('does not reload when rerendered with the same key', async () => {
    const loader = vi.fn(async () => ['value']);
    const { rerender } = render(<Probe loader={loader} />);
    await waitFor(() =>
      expect(screen.getByTestId('state')).toHaveTextContent('data:value'),
    );

    rerender(<Probe loader={() => Promise.resolve(['value'])} />);
    expect(loader).toHaveBeenCalledTimes(1);
  });
});

describe('ResourceState', () => {
  it('shows the accessible loading state', () => {
    const { container } = render(
      <ResourceState loading error={null} onRetry={vi.fn()} loadingLabel="Loading things…">
        <p>Ready</p>
      </ResourceState>,
    );

    expect(screen.getByRole('status')).toHaveTextContent('Loading things…');
    expect(container.querySelector('[aria-busy="true"]')).toBeInTheDocument();
    expect(screen.queryByText('Ready')).not.toBeInTheDocument();
  });

  it('renders the settings skeleton variant', () => {
    const { container } = render(
      <ResourceState
        loading
        error={null}
        onRetry={vi.fn()}
        loadingLabel="Loading settings…"
        skeleton="settings"
      >
        <p>Ready</p>
      </ResourceState>,
    );

    expect(screen.getByRole('status')).toHaveTextContent('Loading settings…');
    expect(container.querySelector('.skeleton-title')).toBeInTheDocument();
    expect(container.querySelectorAll('.skeleton-block')).toHaveLength(2);
  });

  it('shows an alert and calls onRetry', () => {
    const onRetry = vi.fn();
    render(
      <ResourceState
        loading={false}
        error="Could not load"
        onRetry={onRetry}
        loadingLabel="Loading things…"
      >
        <p>Ready</p>
      </ResourceState>,
    );

    expect(screen.getByRole('alert')).toHaveTextContent('Could not load');
    fireEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(screen.queryByText('Ready')).not.toBeInTheDocument();
  });

  it('renders children on success', () => {
    render(
      <ResourceState
        loading={false}
        error={null}
        onRetry={vi.fn()}
        loadingLabel="Loading things…"
      >
        <p>Ready</p>
      </ResourceState>,
    );

    expect(screen.getByText('Ready')).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    expect(screen.queryByRole('status')).not.toBeInTheDocument();
  });
});
