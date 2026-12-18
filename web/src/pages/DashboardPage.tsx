import { useState } from 'react'
import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import UptimeStrip from '@/components/UptimeStrip'
import WorldMetrics from '@/components/WorldMetrics'
import DataTable from '@/components/DataTable'
import { deathCause, deathDate, deathLocation, deathSurvived } from '@/components/DeathTableColumns'
import { DashboardMovement } from './MovementPage'
import { formatDuration, formatNumber, formatRelative } from '@/lib/format'
import { survivorName } from '@/lib/survivorName'
import type { MetricsRange, ServerStatus } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'
import dashboard from './DashboardPage.module.css'

function StatusTile({ status }: { status: ServerStatus | null }) {
  // Three states, not two. Before the first poll we don't know, and showing
  // "offline" would be asserting something we haven't observed.
  const [label, badge] = !status?.known
    ? ['Unknown', styles.badge]
    : status.online
      ? ['Online', `${styles.badge} ${styles.badgeSuccess}`]
      : ['Offline', `${styles.badge} ${styles.badgeError}`]

  return (
    <div className={`${styles.statTile} ${dashboard.statusTile}`}>
      <span className={`${badge} ${dashboard.statusBadge}`}>{label}</span>
      <span className={styles.statLabel}>
        {status?.checked_at ? `Checked ${formatRelative(status.checked_at)}` : 'No poll yet'}
      </span>
    </div>
  )
}

function WorldTelemetryCard({ worldId, historical }: { worldId?: string; historical: boolean }) {
  const { data, error } = useFetch((signal) => necrologApi.worldTelemetry(worldId, signal), [worldId], historical ? undefined : 30_000)
  const sample = data?.sample
  const percentage = (n: number) => new Intl.NumberFormat(undefined, { style: 'percent' }).format(n)
  const date = sample?.game_date && new Date(`${sample.game_date}T00:00:00Z`)
  const gameDate = date && Number.isFinite(date.getTime())
    ? new Intl.DateTimeFormat(undefined, { dateStyle: 'full', timeZone: 'UTC' }).format(date)
    : sample?.game_date
  return <section className={`${styles.card} ${styles.stack}`} aria-label="World time and weather">
    <h2 className={styles.sectionTitle}>In-game date &amp; time</h2>
    {error && <p className={styles.error}>Could not load world telemetry.</p>}
    {data?.status === 'missing' && <p className={styles.muted}>No sample is available for this world.</p>}
    {data?.status === 'invalid' && <p className={styles.warning}>The world telemetry reading is invalid.</p>}
    {sample && <>
      <div>
        {sample.game_time && <div className={dashboard.clock}>{sample.game_time}</div>}
        {gameDate && <p className={dashboard.date}>{gameDate}</p>}
      </div>
      <div className={`${styles.actions} ${dashboard.weather}`}>
        {sample.temperature_c !== undefined && <strong>{sample.temperature_c} °C</strong>}
        {sample.rain !== undefined && <span>Rain {percentage(sample.rain)}</span>}
        {sample.fog !== undefined && <span>Fog {percentage(sample.fog)}</span>}
        {sample.snow !== undefined && <span>Snow {percentage(sample.snow)}</span>}
      </div>
      {sample.days_since_apocalypse !== undefined &&
        <p>{sample.days_since_apocalypse.toLocaleString()} days since the apocalypse began</p>}
      <p className={styles.hint}>{data?.status === 'stale' ? 'Stale sample' : 'Last sample'} · {new Date(sample.observed_at).toLocaleString()}</p>
    </>}
  </section>
}

export default function DashboardPage() {
  const { worldId, active, worlds, historical, worldTelemetry, movementMap } = useWorldView()
  const [metricsPeriod, setMetricsPeriod] = useState<MetricsRange>('24h')
  const { data: stats, error: statsError } = useFetch((signal) => necrologApi.stats(worldId, signal), [worldId], historical ? undefined : 60_000)
  const [killRanking, setKillRanking] = useState<'lifetime' | 'single-life'>('lifetime')
  const killLeaders = stats?.world_id === (worldId ?? active?.id)
    ? (killRanking === 'single-life' ? stats?.zombie_kill_best_lives : stats?.zombie_kill_leaders)
    : undefined
  const { data: status, error: statusError } = useFetch(
    (signal) => historical ? Promise.resolve(null) : necrologApi.serverStatus(worldId, signal),
    [historical, worldId],
    historical ? undefined : 15_000,
  )
  const { data: history, error: historyError } = useFetch(
    (signal) => necrologApi.serverHistory(24, worldId, signal), [worldId], historical ? undefined : 60_000,
  )
  const deathWorld = worldId ?? active?.id
  const { data: recentDeaths, error: deathsError } = useFetch(async (signal) => ({
    world: deathWorld, page: await necrologApi.deaths(8, 0, deathWorld, undefined, undefined, signal),
  }), [deathWorld], historical ? undefined : 30_000)
  const deaths = recentDeaths?.world === deathWorld ? recentDeaths?.page : undefined

  const online = status?.online ? status.players ?? [] : []
  const error = statsError || (!historical && statusError) || historyError || deathsError
  const worldName = worlds.find((world) => world.id === worldId)?.name ?? active?.name ?? 'necroLog'

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>{worldName}</h1>
          <p className={styles.subtitle}>{historical ? 'Historical world overview' : 'Project Zomboid server overview'}</p>
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      {(movementMap || worldTelemetry || !historical) && <div className={movementMap ? dashboard.overview : dashboard.overviewWithoutMap}>
        {movementMap && <DashboardMovement world={worldId} status={status ?? undefined} historical={historical} />}
        {(worldTelemetry || !historical) && <div className={styles.stack}>
          {worldTelemetry && <WorldTelemetryCard worldId={worldId} historical={historical} />}
          {!historical && <section className={`${styles.card} ${styles.stack}`}>
            <header className={styles.pageHeader}>
              <h2 className={styles.sectionTitle}>Online now</h2>
              <Link to={worldLink('/players', worldId)}>Survivors →</Link>
            </header>
            {online.length ? <ul className={dashboard.onlineList}>
              {online.map((p) => <li key={p.id}>
                <Link to={worldLink(`/players/${encodeURIComponent(p.id)}`, worldId)}>{survivorName(p.display_name, p.character_name)}</Link>
                <small className={styles.muted}>{formatDuration(p.total_playtime_ms)} played · {formatNumber(p.death_count)} deaths</small>
              </li>)}
            </ul> : <p className={styles.muted}>{!status?.known ? 'Live player status is unavailable.'
              : status.online ? 'Nobody is connected.' : 'Server is unreachable.'}</p>}
          </section>}
        </div>}
      </div>}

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

      <WorldMetrics key={worldId === undefined ? 'default' : `world:${worldId}`} worldId={worldId} historical={historical}
        period={metricsPeriod} setPeriod={setMetricsPeriod} />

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
        <DataTable label="zombie kill leaderboard" rows={killLeaders} rowKey={(p) => p.player_id}
          empty="No zombie kill counts have been recorded in this world yet." columns={[
            { id: 'player', label: 'Player', value: (p) => survivorName(p.display_name, p.current_character),
              cell: (p) => <Link to={worldLink(`/players/${encodeURIComponent(p.player_id)}`, worldId)}>
                {survivorName(p.display_name, p.current_character)}
              </Link> },
            { id: 'lifetime', label: 'Account lifetime', value: (p) => p.zombie_kills, className: styles.num,
              cell: (p) => formatNumber(p.zombie_kills) },
            { id: 'best', label: 'Best single life', value: (p) => p.best_life_kills, className: styles.num,
              cell: (p) => formatNumber(p.best_life_kills) },
            { id: 'current', label: 'Current life kills', value: (p) => p.current_kills, className: styles.num,
              cell: (p) => formatNumber(p.current_kills) },
          ]} />
      </section>}

      <div>
        <div className={styles.pageHeader}>
          <h2 className={styles.pageTitle}>Recent deaths</h2>
          <Link to={worldLink('/obituaries', worldId)} className={styles.subtitle}>View all →</Link>
        </div>
        <DataTable label="recent deaths" rows={deaths?.items} rowKey={(d) => d.id} empty="No deaths recorded yet."
          columns={[
            { id: 'survivor', label: 'Survivor', value: (d) => survivorName(d.display_name, d.character_name),
              cell: (d) => d.player_id
                ? <Link to={worldLink(`/players/${encodeURIComponent(d.player_id)}`, worldId)}>{survivorName(d.display_name, d.character_name)}</Link>
                : survivorName(d.display_name, d.character_name) },
            deathCause, deathSurvived, deathLocation,
            { ...deathDate, label: 'When', cell: (d) => formatRelative(d.died_at) },
          ]} />
      </div>
    </div>
  )
}
