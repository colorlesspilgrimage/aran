import type { ReactNode } from 'react';

type SkeletonVariant = 'block' | 'settings';

interface ResourceStateProps {
  loading: boolean;
  error: string | null;
  onRetry: () => void;
  loadingLabel: string;
  skeleton?: SkeletonVariant;
  children: ReactNode;
}

export function SectionLoading({
  label,
  skeleton = 'block',
}: {
  label: string;
  skeleton?: SkeletonVariant;
}) {
  if (skeleton === 'settings') {
    return (
      <div aria-busy="true">
        <span className="sr-only" role="status">
          {label}
        </span>
        <div className="panel panel-pad" aria-hidden="true">
          <div className="skeleton skeleton-title" />
          <div className="skeleton skeleton-block" />
          <div className="skeleton skeleton-block" />
        </div>
      </div>
    );
  }
  return (
    <div aria-busy="true">
      <span className="sr-only" role="status">
        {label}
      </span>
      <div aria-hidden="true">
        <div className="skeleton skeleton-block" />
      </div>
    </div>
  );
}

export function SectionError({
  message,
  onRetry,
}: {
  message: string;
  onRetry: () => void;
}) {
  return (
    <div className="alert" role="alert">
      <p>{message}</p>
      <button type="button" className="btn btn-secondary" onClick={onRetry}>
        Try again
      </button>
    </div>
  );
}

export default function ResourceState({
  loading,
  error,
  onRetry,
  loadingLabel,
  skeleton = 'block',
  children,
}: ResourceStateProps) {
  if (loading) return <SectionLoading label={loadingLabel} skeleton={skeleton} />;
  if (error) return <SectionError message={error} onRetry={onRetry} />;
  return <>{children}</>;
}

export function ActionFeedback({
  error,
  status,
  statusClassName = 'form-status',
}: {
  error: string | null;
  status?: string | null;
  statusClassName?: string;
}) {
  return (
    <>
      {error && (
        <div className="alert" role="alert">
          <p>{error}</p>
        </div>
      )}
      {status && (
        <p className={statusClassName} role="status">
          {status}
        </p>
      )}
    </>
  );
}
