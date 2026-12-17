import { useState, type ReactNode } from 'react'
import type { TableQuery } from '@/lib/tableQuery'
import styles from '@/styles/shared.module.css'

type CellValue = string | number | null | undefined

export interface TableColumn<Row> {
  id: string
  label: string
  value?: (row: Row) => CellValue
  cell?: (row: Row) => ReactNode
  search?: (row: Row) => string
  className?: string
}

interface Props<Row> {
  label: string
  rows?: readonly Row[] | null
  columns: readonly TableColumn<Row>[]
  rowKey: (row: Row) => string | number
  empty: string
  loading?: boolean
  remote?: { query: TableQuery; change: (query: TableQuery) => void }
}

const alphabet = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

function compare(a: CellValue, b: CellValue, descending: boolean) {
  if (a == null || b == null) return a == null ? (b == null ? 0 : 1) : -1
  const order = typeof a === 'number' && typeof b === 'number'
    ? a - b : alphabet.compare(String(a), String(b))
  return descending ? -order : order
}

export default function DataTable<Row>({ label, rows, columns, rowKey, empty, loading, remote }: Props<Row>) {
  const [local, setLocal] = useState<TableQuery>({ filter: '' })
  const query = remote?.query ?? local
  const change = remote?.change ?? setLocal
  const filter = query.filter.trim().toLocaleLowerCase()
  let shown = rows ?? []

  if (!remote) {
    if (filter) {
      shown = shown.filter((row) => columns.some((column) =>
        String(column.search?.(row) ?? column.value?.(row) ?? '').toLocaleLowerCase().includes(filter),
      ))
    }
    const value = columns.find(({ id }) => id === query.sort)?.value
    if (value) shown = [...shown].sort((a, b) => compare(value(a), value(b), query.direction === 'desc'))
  }

  return <div>
    <label className={styles.tableFilter}>
      <span className={styles.label}>Filter {label}</span>
      <input className={styles.input} type="search" maxLength={128} value={query.filter}
        onChange={(event) => change({ ...query, filter: event.target.value })} />
    </label>
    <div className={styles.tableWrap} aria-busy={loading || undefined}>
      <table className={styles.table} aria-label={label}>
        <thead><tr>
          {columns.map(({ id, label: heading, value }) => {
            const selected = query.sort === id
            const descending = query.direction === 'desc'
            return <th key={id} scope="col" aria-sort={selected ? (descending ? 'descending' : 'ascending') : undefined}>
              {value ? <button type="button" className={styles.sortHeader}
                onClick={() => change({ ...query, sort: id, direction: selected && !descending ? 'desc' : 'asc' })}>
                {heading}<span aria-hidden="true">{selected ? (descending ? '↓' : '↑') : '↕'}</span>
              </button> : heading}
            </th>
          })}
        </tr></thead>
        <tbody>{shown.map((row) => <tr key={rowKey(row)}>
          {columns.map((column) => <td key={column.id} className={column.className}>
            {column.cell ? column.cell(row) : column.value?.(row) ?? '—'}
          </td>)}
        </tr>)}</tbody>
      </table>
      {!shown.length && <p className={styles.empty} role="status">
        {loading ? 'Loading…' : filter ? 'No matching rows.' : empty}
      </p>}
    </div>
  </div>
}

export function TablePagination({ limit, offset, count, total, loading, onChange }: {
  limit: number; offset: number; count: number; total: number; loading: boolean; onChange: (offset: number) => void
}) {
  if (total <= limit && offset === 0) return null
  return <div className={styles.pageHeader}>
    <button type="button" className={`${styles.button} ${styles.buttonGhost}`}
      disabled={loading || offset === 0} onClick={() => onChange(Math.max(0, offset - limit))}>← Previous</button>
    <span className={styles.subtitle} aria-live="polite">
      {count > 0 ? `${offset + 1}–${offset + count} of ${total}` : loading ? 'Loading page…' : `0 of ${total}`}
    </span>
    <button type="button" className={`${styles.button} ${styles.buttonGhost}`}
      disabled={loading || offset + count >= total} onClick={() => onChange(offset + limit)}>Next →</button>
  </div>
}
