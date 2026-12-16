import { useCallback, useEffect, useRef, useState } from 'react'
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
  const request = useRef(0)

  const load = useCallback(() => {
    const current = ++request.current
    setLoading(true)
    setError(null)
    setUnauthorized(false)
    fetcher()
      .then((d) => {
        if (request.current === current) setData(d)
      })
      .catch((e) => {
        if (request.current !== current) return
        if (e instanceof ApiError && e.status === 401) setUnauthorized(true)
        setError(e instanceof Error ? e.message : 'request failed')
      })
      .finally(() => {
        if (request.current === current) setLoading(false)
      })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)

  useEffect(() => {
    load()
    return () => { request.current++ }
  }, [load])

  return { data, loading, error, unauthorized, reload: load }
}
