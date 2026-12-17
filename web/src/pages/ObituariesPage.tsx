import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { testApi } from '@/api/obituary'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import { formatSurvival, formatTime } from '@/lib/format'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

export default function ObituariesPage({ canAdmin }: { canAdmin: boolean }) {
  const { worldId, historical } = useWorldView()
  const [search] = useSearchParams()
  const death = search.get('death') || undefined
  const [offset, setOffset] = useState(0)
  const { data, loading, error, reload } =
    useFetch(() => necrologApi.deaths(PAGE_SIZE, offset, worldId, death), [offset, worldId, death])
  const [note, setNote] = useState<string | null>(null)
  const [failure, setFailure] = useState<string | null>(null)

  const total = data?.total ?? 0
  const shown = offset + (data?.items.length ?? 0)

  async function regenerate(deathId: number) {
    setNote(null)
    setFailure(null)
    try {
      await testApi.regenerate(deathId)
      setNote('Queued — the obituary job will rewrite this death on its next run.')
      reload()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'request failed')
    }
  }

  return (
    <div className={`${styles.page} ${styles.reading}`}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>{death ? 'Obituary' : 'Obituaries'}</h1>
          {death ? <Link to={worldLink('/obituaries', worldId)}>All obituaries</Link> :
            <p className={styles.subtitle}>{total > 0 ? `${total} deaths recorded` : 'Nobody has died yet'}</p>}
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}
      {failure && <div className={styles.error}>{failure}</div>}
      {note && <div className={styles.success}>{note}</div>}

      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Survivor</th>
              <th>Cause</th>
              <th>Survived</th>
              <th>Location</th>
              <th>Died</th>
              {canAdmin && !historical && <th />}
            </tr>
          </thead>
          <tbody>
            {!error && data?.items.map((d) => (
              <tr key={d.id}>
                <td>
                  {d.player_id ? (
                    <Link to={worldLink(`/players/${encodeURIComponent(d.player_id)}`, worldId)}>{survivorName(d.display_name, d.character_name)}</Link>
                  ) : (
                    survivorName(d.display_name, d.character_name)
                  )}
                  {/* The written obituary sits under the name rather than in a
                      column of its own: it is prose, and a table cell would
                      squeeze it into a sliver. The headline above it is the
                      one Discord actually posted. */}
                  {d.obituary_title && (
                    <p className={styles.proseTitle}>{d.obituary_title}</p>
                  )}
                  {d.obituary && <p className={styles.prose}>{d.obituary}</p>}
                  {d.zombie_kills !== undefined && <p className={styles.muted}>
                    Zombies killed · {d.zombie_kills.toLocaleString()}
                  </p>}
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
                {canAdmin && !historical && <td>
                  <button
                    className={`${styles.button} ${styles.buttonGhost}`}
                    onClick={() => regenerate(d.id)}
                    title={
                      d.obituary
                        ? 'Write this obituary again'
                        : 'No obituary was written — queue one'
                    }
                  >
                    {d.obituary ? 'Regenerate' : 'Write'}
                  </button>
                </td>}
              </tr>
            ))}
          </tbody>
        </table>
        {!loading && !death && total === 0 && (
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
