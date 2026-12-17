import { useEffect, useState } from 'react'
import type { TableQuery } from '@/lib/tableQuery'
import type { Page } from '@/types/necrolog'
import { useFetch } from './useFetch'

export function useTablePage<Row>(
  load: (offset: number, query: TableQuery, signal: AbortSignal) => Promise<Page<Row>>,
  scope: string,
  refreshMs?: number,
) {
  const [query, setQuery] = useState<TableQuery>({ filter: '' })
  const [{ filter, offset }, setPage] = useState({ filter: '', offset: 0 })

  useEffect(() => {
    const next = query.filter.trim()
    const timer = window.setTimeout(() => {
      setPage((page) => page.filter === next ? page : { filter: next, offset: 0 })
    }, 200)
    return () => window.clearTimeout(timer)
  }, [query.filter])

  const key = JSON.stringify([scope, offset, filter, query.sort, query.direction])
  const { data, loading, error, reload } = useFetch(async (signal) => ({
    key, page: await load(offset, { ...query, filter }, signal),
  }), [key], refreshMs)
  const page = data?.key === key ? data.page : undefined

  function change(next: TableQuery) {
    setQuery(next)
    if (next.sort !== query.sort || next.direction !== query.direction) {
      setPage({ filter: next.filter.trim(), offset: 0 })
    }
  }

  return {
    data: page, error, loading: loading || (!page && !error) || query.filter.trim() !== filter,
    reload, offset, setOffset: (offset: number) => setPage((page) => ({ ...page, offset })), controls: { query, change },
  }
}
