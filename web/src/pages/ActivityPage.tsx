import { useState } from 'react'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { formatTime } from '@/lib/format'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

const KINDS = [
  { value: '', label: 'All' },
  { value: 'player.connected', label: 'Connects' },
  { value: 'player.disconnected', label: 'Disconnects' },
  { value: 'player.died', label: 'Deaths' },
  { value: 'skill.snapshot', label: 'Skills' },
  { value: 'character.created', label: 'New characters' },
]

export default function ActivityPage() {
  const { worldId } = useWorldView()
  const [offset, setOffset] = useState(0)
  const [kind, setKind] = useState('')
  const { data, loading, error } = useFetch(
    () => necrologApi.events(PAGE_SIZE, offset, kind || undefined, worldId),
    [offset, kind, worldId],
  )

  const total = data?.total ?? 0
  const shown = offset + (data?.items.length ?? 0)

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>Activity</h1>
          <p className={styles.subtitle}>Raw event log — everything ingested, in order</p>
        </div>
        <div>
          {KINDS.map((k) => (
            <button
              key={k.value}
              className={`${styles.button} ${kind === k.value ? '' : styles.buttonGhost}`}
              style={{ marginLeft: 6 }}
              onClick={() => { setKind(k.value); setOffset(0) }}
            >
              {k.label}
            </button>
          ))}
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>When</th>
              <th>Kind</th>
              <th>Survivor</th>
              <th>Source</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map((e) => (
              <tr key={e.id}>
                <td className={styles.muted}>{formatTime(e.ts)}</td>
                <td>{e.kind}</td>
                <td>{e.actor || '—'}</td>
                <td className={styles.muted}>{e.source}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {!loading && total === 0 && (
          <div className={styles.empty}>No events yet.</div>
        )}
      </div>

      {total > PAGE_SIZE && (
        <div className={styles.pageHeader}>
          <button
            className={`${styles.button} ${styles.buttonGhost}`}
            disabled={offset === 0}
            onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
          >
            ← Previous
          </button>
          <span className={styles.subtitle}>{offset + 1}–{shown} of {total}</span>
          <button
            className={`${styles.button} ${styles.buttonGhost}`}
            disabled={shown >= total}
            onClick={() => setOffset(offset + PAGE_SIZE)}
          >
            Next →
          </button>
        </div>
      )}
    </div>
  )
}
