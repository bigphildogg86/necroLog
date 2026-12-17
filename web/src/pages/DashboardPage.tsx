import { useState } from 'react'
import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import UptimeStrip from '@/components/UptimeStrip'
import WorldMetrics from '@/components/WorldMetrics'
import { formatDuration, formatNumber, formatRelative, formatSurvival } from '@/lib/format'
import type { Death, MetricsRange, ServerStatus } from '@/types/necrolog'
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

function DeathRow({ death, worldId }: { death: Death; worldId?: string }) {
  return (
    <tr>
      <td>
        {death.player_id ? (
          <Link to={worldLink(`/players/${encodeURIComponent(death.player_id)}`, worldId)}>{death.display_name}</Link>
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

function WorldTelemetryCard({ worldId }: { worldId?: string }) {
  const { data, error } = useFetch((signal) => necrologApi.worldTelemetry(worldId, signal), [worldId], 30_000)
  const sample = data?.sample
  const percentage = (n: number) => new Intl.NumberFormat(undefined, { style: 'percent' }).format(n)
  return <section className={`${styles.card} ${styles.stack}`} aria-label="World time and weather">
    <h2 className={styles.sectionTitle}>World time and weather</h2>
    {error && <p className={styles.error}>Could not load world telemetry.</p>}
    {data?.status === 'missing' && <p className={styles.muted}>No sample is available for this world.</p>}
    {data?.status === 'invalid' && <p className={styles.warning}>The world telemetry reading is invalid.</p>}
    {sample && <>
      <p className={styles.hint}>{data?.status === 'stale' ? 'Stale sample' : 'Last sample'} · {new Date(sample.observed_at).toLocaleString()}</p>
      <div className={styles.actions}>
        {(sample.game_date || sample.game_time) && <span>
          In-game {[sample.game_date, sample.game_time].filter(Boolean).join(' at ')}
        </span>}
        {sample.days_since_apocalypse !== undefined &&
          <span>{sample.days_since_apocalypse.toLocaleString()} days since the apocalypse began</span>}
        {sample.temperature_c !== undefined && <span>{sample.temperature_c} °C</span>}
        {sample.rain !== undefined && <span>Rain {percentage(sample.rain)}</span>}
        {sample.fog !== undefined && <span>Fog {percentage(sample.fog)}</span>}
        {sample.snow !== undefined && <span>Snow {percentage(sample.snow)}</span>}
      </div>
    </>}
  </section>
}

export default function DashboardPage() {
  const { worldId, active, historical, worldTelemetry } = useWorldView()
  const [metricsPeriod, setMetricsPeriod] = useState<MetricsRange>('24h')
  const { data: stats, error: statsError } = useFetch((signal) => necrologApi.stats(worldId, signal), [worldId], 60_000)
  const [killRanking, setKillRanking] = useState<'lifetime' | 'single-life'>('lifetime')
  const killLeaders = stats?.world_id === (worldId ?? active?.id)
    ? (killRanking === 'single-life' ? stats?.zombie_kill_best_lives : stats?.zombie_kill_leaders)
    : undefined
  const { data: status, error: statusError } = useFetch(
    () => historical ? Promise.resolve(null) : necrologApi.serverStatus(worldId),
    [historical, worldId],
    historical ? undefined : 15_000,
  )
  const { data: history, error: historyError } = useFetch(() => necrologApi.serverHistory(24, worldId), [worldId])
  const { data: deaths, error: deathsError } = useFetch(() => necrologApi.deaths(8, 0, worldId), [worldId])

  const online = status?.online ? status.players ?? [] : []
  const error = statsError || (!historical && statusError) || historyError || deathsError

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
        {!historical && (
          <>
            <StatusTile status={status} />
            <div className={styles.statTile}>
              <span className={styles.statValue}>
                {status?.online ? formatNumber(online.length) : <span aria-label="Online count unavailable">—</span>}
              </span>
              <span className={styles.statLabel}>Online now</span>
            </div>
          </>
        )}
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

      <WorldMetrics key={worldId === undefined ? 'default' : `world:${worldId}`} worldId={worldId}
        period={metricsPeriod} setPeriod={setMetricsPeriod} />
      {worldTelemetry && <WorldTelemetryCard worldId={worldId} />}

      {!historical && <div>
        <h2 className={styles.pageTitle}>Online now</h2>
        <div className={styles.tableWrap}>
          {online.length === 0 ? (
            <div className={styles.empty}>
              {!status?.known
                ? 'Live player status is unavailable.'
                : status.online ? 'Nobody is connected.' : 'Server is unreachable.'}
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
                    <td><Link to={worldLink(`/players/${encodeURIComponent(p.id)}`, worldId)}>{p.display_name}</Link></td>
                    <td className={styles.num}>{p.death_count}</td>
                    <td className={styles.num}>{formatDuration(p.total_playtime_ms)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>}

      {killLeaders && <section aria-labelledby="zombie-kill-leaderboard">
        <div className={styles.pageHeader}>
          <div>
            <h2 className={styles.pageTitle} id="zombie-kill-leaderboard">Zombie kill leaderboard</h2>
            <p className={styles.subtitle}>Top 10 players in this world by recorded kills.</p>
            <label>
              Rank by{' '}
              <select value={killRanking} onChange={(event) => setKillRanking(event.target.value === 'single-life' ? 'single-life' : 'lifetime')}>
                <option value="lifetime">Account lifetime</option>
                <option value="single-life">Best single life</option>
              </select>
            </label>
          </div>
        </div>
        <div className={styles.tableWrap}>
          {killLeaders.length === 0 ? (
            <div className={styles.empty}>No zombie kill counts have been recorded in this world yet.</div>
          ) : (
            <table className={styles.table}>
              <thead>
                <tr>
                  <th scope="col">Player</th>
                  <th scope="col">Account lifetime</th>
                  <th scope="col">Best single life</th>
                  <th scope="col">Current character</th>
                </tr>
              </thead>
              <tbody>
                {killLeaders.map((player) => (
                  <tr key={player.player_id}>
                    <td>
                      <Link to={worldLink(`/players/${encodeURIComponent(player.player_id)}`, worldId)}>
                        {player.display_name}
                      </Link>
                    </td>
                    <td className={styles.num}>{formatNumber(player.zombie_kills)}</td>
                    <td className={styles.num}>{formatNumber(player.best_life_kills)}</td>
                    <td className={styles.num}>
                      {player.current_character ? `${player.current_character} · ${formatNumber(player.current_kills)}` : formatNumber(player.current_kills)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </section>}

      <div>
        <div className={styles.pageHeader}>
          <h2 className={styles.pageTitle}>Recent deaths</h2>
          <Link to={worldLink('/obituaries', worldId)} className={styles.subtitle}>View all →</Link>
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
                {deaths?.items.map((d) => <DeathRow key={d.id} death={d} worldId={worldId} />)}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </div>
  )
}
