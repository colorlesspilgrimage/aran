import { useCallback, useEffect, useRef, useState } from 'react';
import type { Dispatch, SetStateAction } from 'react';
import { errorMessage } from '../api';

export interface OrgResourceResult<T> {
  data: T | null;
  setData: Dispatch<SetStateAction<T | null>>;
  loading: boolean;
  error: string | null;
  reload: () => void;
}

/**
 * Loads an org-scoped async resource and exposes loading/error/retry state.
 *
 * `key` identifies the resource (usually the orgId, or a composite key). Changing
 * it or calling `reload` triggers a fresh load. The loader is kept in a ref so
 * callers can pass an inline function without causing a fetch on every render.
 */
export function useOrgResource<T>(
  key: string | null,
  loader: () => Promise<T>,
  onLoaded?: (data: T) => void,
): OrgResourceResult<T> {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(key !== null);
  const [error, setError] = useState<string | null>(null);
  const [reloadKey, setReloadKey] = useState(0);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;
  const onLoadedRef = useRef(onLoaded);
  onLoadedRef.current = onLoaded;

  useEffect(() => {
    if (key === null) {
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    loaderRef
      .current()
      .then((value) => {
        if (cancelled) return;
        onLoadedRef.current?.(value);
        setData(value);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [key, reloadKey]);

  const reload = useCallback(() => {
    setReloadKey((n) => n + 1);
  }, []);

  return { data, setData, loading, error, reload };
}
