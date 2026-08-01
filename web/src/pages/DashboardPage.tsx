import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import UptimeStrip from '@/components/UptimeStrip'
import { formatDuration, formatNumber, formatRelative, formatSurvival } from '@/lib/format'
import type { Death, ServerPing, ServerStatus, Stats } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'

function StatusTile({ status }: { status: ServerStatus | null }) {
  // Three states, not two. Before the first poll we don't know, and showing
  // "offline" would be asserting something we haven't observed.
  const [label, badge] = !status?.known
    ? ['Unknown', styles.badge]
    : status.online
      ? ['Online', `${styles.badge} ${styles.badgeSuccess}`]
      : ['Offline', `${styles.badge} ${styles.badgeError}`]

  return (
    <div className={styles.statTile}>
      <span className={styles.statValue}>
        <span className={badge}>{label}</span>
      </span>
      <span className={styles.statLabel}>
        {status?.checked_at ? `Checked ${formatRelative(status.checked_at)}` : 'No poll yet'}
      </span>
    </div>
  )
}

function DeathRow({ death }: { death: Death }) {
  return (
    <tr>
      <td>
        {death.player_id ? (
          <Link to={`/players/${death.player_id}`}>{death.display_name}</Link>
        ) : (
          death.display_name
        )}
      </td>
      <td>
        {death.is_pvp ? (
          <span className={`${styles.badge} ${styles.badgeError}`}>PvP</span>
        ) : (
          <span className={styles.badge}>Zombie</span>
        )}
      </td>
      <td className={styles.num}>{formatSurvival(death.hours_alive)}</td>
      <td className={styles.muted}>{formatRelative(death.died_at)}</td>
    </tr>
  )
}

export default function DashboardPage() {
  const { data: stats } = useFetch<Stats>(() => necrologApi.stats(), [])
  const { data: status, error } = useFetch<ServerStatus>(() => necrologApi.serverStatus(), [])
  const { data: history } = useFetch<ServerPing[]>(() => necrologApi.serverHistory(24), [])
  const { data: deaths } = useFetch(() => necrologApi.deaths(8, 0), [])

  const online = status?.players ?? []

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>necroLog</h1>
          <p className={styles.subtitle}>Project Zomboid server dashboard</p>
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      <div className={styles.statGrid}>
        <StatusTile status={status} />
        <div className={styles.statTile}>
          <span className={styles.statValue}>{formatNumber(stats?.online_players)}</span>
          <span className={styles.statLabel}>Online now</span>
        </div>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{formatNumber(stats?.total_players)}</span>
          <span className={styles.statLabel}>Survivors known</span>
        </div>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{formatNumber(stats?.total_deaths)}</span>
          <span className={styles.statLabel}>Deaths</span>
        </div>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{formatDuration(stats?.total_playtime_ms)}</span>
          <span className={styles.statLabel}>Total playtime</span>
        </div>
      </div>

      <div className={styles.card}>
        <UptimeStrip pings={history ?? []} hours={24} />
      </div>

      <div>
        <h2 className={styles.pageTitle}>Online now</h2>
        <div className={styles.tableWrap}>
          {online.length === 0 ? (
            <div className={styles.empty}>
              {status?.known && !status.online
                ? 'Server is unreachable.'
                : 'Nobody is connected.'}
            </div>
          ) : (
            <table className={styles.table}>
              <thead>
                <tr>
                  <th>Survivor</th>
                  <th>Deaths</th>
                  <th>Playtime</th>
                </tr>
              </thead>
              <tbody>
                {online.map((p) => (
                  <tr key={p.id}>
                    <td><Link to={`/players/${p.id}`}>{p.display_name}</Link></td>
                    <td className={styles.num}>{p.death_count}</td>
                    <td className={styles.num}>{formatDuration(p.total_playtime_ms)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>

      <div>
        <div className={styles.pageHeader}>
          <h2 className={styles.pageTitle}>Recent deaths</h2>
          <Link to="/obituaries" className={styles.subtitle}>View all →</Link>
        </div>
        <div className={styles.tableWrap}>
          {deaths?.items.length === 0 ? (
            <div className={styles.empty}>No deaths recorded yet.</div>
          ) : (
            <table className={styles.table}>
              <thead>
                <tr>
                  <th>Survivor</th>
                  <th>Cause</th>
                  <th>Survived</th>
                  <th>When</th>
                </tr>
              </thead>
              <tbody>
                {deaths?.items.map((d, i) => <DeathRow key={i} death={d} />)}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </div>
  )
}
