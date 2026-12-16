import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError } from '@/api/client'

/**
 * Shared loader: fetch on mount and dependency changes, optionally on an
 * interval. A 401 is surfaced as `unauthorized` so pages can
 * bounce to the login screen.
 */
export function useFetch<T>(fetcher: (signal: AbortSignal) => Promise<T>, deps: unknown[] = [], refreshMs?: number) {
  const [data, setData] = useState<T | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [unauthorized, setUnauthorized] = useState(false)
  const request = useRef(0)
  const currentFetch = useRef<AbortController>()

  const load = useCallback(() => {
    const current = ++request.current
    currentFetch.current?.abort()
    const controller = new AbortController()
    currentFetch.current = controller
    setLoading(true)
    setError(null)
    setUnauthorized(false)
    fetcher(controller.signal)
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
    return () => {
      request.current++
      currentFetch.current?.abort()
    }
  }, [load])

  useEffect(() => {
    if (!refreshMs) return
    const interval = window.setInterval(load, refreshMs)
    return () => window.clearInterval(interval)
  }, [load, refreshMs])

  return { data, loading, error, unauthorized, reload: load }
}
