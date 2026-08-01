import { useCallback, useEffect, useState } from 'react'
import { ApiError } from '@/api/client'

/**
 * Shared loader: fetch once on mount (and when deps change), expose
 * loading/error/reload. A 401 is surfaced as `unauthorized` so pages can
 * bounce to the login screen.
 */
export function useFetch<T>(fetcher: () => Promise<T>, deps: unknown[] = []) {
  const [data, setData] = useState<T | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [unauthorized, setUnauthorized] = useState(false)

  const load = useCallback(() => {
    setLoading(true)
    setError(null)
    fetcher()
      .then((d) => setData(d))
      .catch((e) => {
        if (e instanceof ApiError && e.status === 401) setUnauthorized(true)
        setError(e instanceof Error ? e.message : 'request failed')
      })
      .finally(() => setLoading(false))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)

  useEffect(load, [load])

  return { data, loading, error, unauthorized, reload: load }
}
