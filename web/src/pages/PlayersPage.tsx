import { useState } from 'react'
import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import { formatDuration, formatRelative } from '@/lib/format'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

export default function PlayersPage() {
  const { worldId, historical } = useWorldView()
  const [offset, setOffset] = useState(0)
  const { data, loading, error } = useFetch(
    () => necrologApi.players(PAGE_SIZE, offset, worldId), [offset, worldId], historical ? undefined : 15_000,
  )

  const total = data?.total ?? 0
  const shown = offset + (data?.items.length ?? 0)

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>Survivors</h1>
          <p className={styles.subtitle}>
            {total > 0 ? `${total} known` : 'Nobody recorded yet'}
          </p>
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Survivor</th>
              <th>Status</th>
              <th>Playtime</th>
              <th>Sessions</th>
              <th>Deaths</th>
              <th>Last seen</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map((p) => (
              <tr key={p.id}>
                <td><Link to={worldLink(`/players/${encodeURIComponent(p.id)}`, worldId)}>{survivorName(p.display_name, p.character_name)}</Link></td>
                <td>
                  {historical ? (
                    <span className={styles.badge}>Historical</span>
                  ) : p.online ? (
                    <span className={`${styles.badge} ${styles.badgeSuccess}`}>online</span>
                  ) : (
                    <span className={styles.badge}>offline</span>
                  )}
                </td>
                <td className={styles.num}>{formatDuration(p.total_playtime_ms)}</td>
                <td className={styles.num}>{p.session_count}</td>
                <td className={styles.num}>{p.death_count}</td>
                <td className={styles.muted}>{formatRelative(p.last_seen_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {!loading && total === 0 && (
          <div className={styles.empty}>
            {historical ? 'No survivors recorded for this world.' : 'No survivors yet. Run the log-sync job from the System page.'}
          </div>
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
