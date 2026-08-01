import { useState } from 'react'
import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { formatSurvival, formatTime } from '@/lib/format'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

export default function ObituariesPage() {
  const [offset, setOffset] = useState(0)
  const { data, loading, error } = useFetch(() => necrologApi.deaths(PAGE_SIZE, offset), [offset])

  const total = data?.total ?? 0
  const shown = offset + (data?.items.length ?? 0)

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>Obituaries</h1>
          <p className={styles.subtitle}>
            {total > 0 ? `${total} deaths recorded` : 'Nobody has died yet'}
          </p>
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Survivor</th>
              <th>Cause</th>
              <th>Survived</th>
              <th>Location</th>
              <th>Died</th>
            </tr>
          </thead>
          <tbody>
            {data?.items.map((d, i) => (
              <tr key={i}>
                <td>
                  {d.player_id ? (
                    <Link to={`/players/${d.player_id}`}>{d.display_name}</Link>
                  ) : (
                    d.display_name
                  )}
                </td>
                <td>
                  {d.is_pvp ? (
                    <span className={`${styles.badge} ${styles.badgeError}`}>PvP</span>
                  ) : (
                    <span className={styles.badge}>Zombie</span>
                  )}
                </td>
                <td className={styles.num}>{formatSurvival(d.hours_alive)}</td>
                <td className={styles.muted}>
                  {d.x !== undefined ? `${Math.round(d.x)}, ${Math.round(d.y!)}` : '—'}
                </td>
                <td className={styles.muted}>{formatTime(d.died_at)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {!loading && total === 0 && (
          <div className={styles.empty}>No deaths recorded yet.</div>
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
