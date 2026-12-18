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

  const load = useCallback((background: boolean) => {
    if (background && (document.hidden || currentFetch.current)) return
    const current = ++request.current
    currentFetch.current?.abort()
    const controller = new AbortController()
    currentFetch.current = controller
    if (!background) {
      setLoading(true)
      setError(null)
      setUnauthorized(false)
    }
    fetcher(controller.signal)
      .then((d) => {
        if (request.current !== current) return
        setData(d)
        setError(null)
        setUnauthorized(false)
      })
      .catch((e) => {
        if (request.current !== current) return
        const unauthorized = e instanceof ApiError && e.status === 401
        if (unauthorized) setUnauthorized(true)
        if (!background || unauthorized) setError(e instanceof Error ? e.message : 'request failed')
      })
      .finally(() => {
        if (request.current !== current) return
        currentFetch.current = undefined
        setLoading(false)
      })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)

  const reload = useCallback(() => load(false), [load])

  useEffect(() => {
    reload()
    return () => {
      request.current++
      currentFetch.current?.abort()
      currentFetch.current = undefined
    }
  }, [reload])

  useEffect(() => {
    if (!refreshMs) return
    const refresh = () => load(true)
    const interval = window.setInterval(refresh, refreshMs)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      window.clearInterval(interval)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [load, refreshMs])

  return { data, loading, error, unauthorized, reload }
}
