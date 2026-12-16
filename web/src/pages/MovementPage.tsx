import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import MovementCanvas from '@/components/MovementCanvas'
import MapBackgroundControls, { type MapBackground } from '@/components/MapBackgroundControls'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import type { MetricsRange, Movement } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './MovementPage.module.css'

const pageSize = 50
const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })
const coordinate = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 })
const eventLabels: Record<string, string> = {
  'player.login': 'Login', 'player.connected': 'Connection', 'player.disconnected': 'Disconnection',
  'player.died': 'Death', 'skill.snapshot': 'Skill snapshot', 'character.created': 'Character creation',
}

function localDay(date: Date) {
  return [date.getFullYear(), date.getMonth() + 1, date.getDate()].map((part) => String(part).padStart(2, '0')).join('-')
}

function MovementView({ data, background }: { data: Movement; background: MapBackground | null }) {
  const { tracks, samples } = data.telemetry
  const logs = data.log_positions
  const points = useMemo(() => [...tracks.flat(), ...logs].sort((a, b) => a.at - b.at), [tracks, logs])
  const [position, setPosition] = useState<number>()
  const index = Math.min(position ?? points.length - 1, points.length - 1)
  const current = points[index]

  return <>
    {data.metrics === 'unavailable' && <p className={shared.error}>Prometheus is unavailable. Log observations are still shown.</p>}
    {!current ? <div className={styles.noData}>No positions were recorded for this survivor in the selected interval.</div> :
      <div className={styles.workspace}>
        <div>
          <MovementCanvas tracks={tracks} logs={logs} points={points} selected={current} background={background}
            basemap={data.basemap} worldId={data.world_id}
            onSelect={(point) => setPosition(points.indexOf(point))} />
          <div className={styles.replay}>
            <label htmlFor="movement-timeline">Replay observations</label>
            <input id="movement-timeline" type="range" min="0" max={points.length - 1} value={index}
              disabled={points.length < 2} aria-valuetext={dateTime.format(current.at)}
              onChange={(event) => setPosition(Number(event.target.value))} />
            <div className={styles.replayEnds}>
              <span>{dateTime.format(points[0].at)}</span>
              <span>{dateTime.format(points[points.length - 1].at)}</span>
            </div>
          </div>
        </div>
        <aside className={styles.inspector} aria-label="Selected observation">
          <h2>Selected observation</h2>
          <span className={styles.source}>{current.kind ? eventLabels[current.kind] ?? current.kind : 'Prometheus position'}</span>
          <time dateTime={new Date(current.at).toISOString()}>{dateTime.format(current.at)}</time>
          <dl className={styles.coords}>
            <div><dt>X</dt><dd>{coordinate.format(current.x)}</dd></div>
            <div><dt>Y</dt><dd>{coordinate.format(current.y)}</dd></div>
            {current.z !== undefined && <div><dt>Level</dt><dd>{coordinate.format(current.z)}</dd></div>}
          </dl>
          <div className={styles.legend}>
            <span><i className={styles.trackKey} /> Prometheus trail <b>{samples.toLocaleString()}</b></span>
            <span><i className={styles.logKey} /> Log observations <b>{logs.length.toLocaleString()}</b></span>
          </div>
          <p className={styles.note}>Trail lines stop at gaps in sampling. Log markers show individual recorded locations.</p>
          {samples > points.length - logs.length && <p className={styles.note}>The trail is sampled for display.</p>}
          {data.log_limit && <p className={styles.note}>Showing the most recent 600 log observations.</p>}
        </aside>
      </div>}
  </>
}

function SelectedMovement({ player, period, world, end, background }: {
  player: string; period: MetricsRange; world?: string; end?: number; background: MapBackground | null
}) {
  const { data, error, loading, reload } = useFetch(() => necrologApi.movement(player, period, world, end), [player, period, world, end])
  return <>
    <div className={styles.mapHeader}>
      <span>{background || data?.basemap ? 'World map' : 'World tile grid'}</span>
      <button type="button" onClick={reload} disabled={loading}>Refresh</button>
    </div>
    {loading && !data && <p className={styles.noData} role="status">Loading movement…</p>}
    {error && <p className={shared.error}>{error}</p>}
    {data && <MovementView data={data} background={background} />}
  </>
}

function MovementControls({ worldId }: { worldId?: string }) {
  const [offset, setOffset] = useState(0)
  const [selected, setSelected] = useState('')
  const [period, setPeriod] = useState<MetricsRange>('24h')
  const [day, setDay] = useState('')
  const [background, setBackground] = useState<MapBackground | null>(null)
  useEffect(() => () => background?.bitmap.close(), [background])
  const { data, loading, error } = useFetch(() => necrologApi.players(pageSize, offset, worldId), [offset, worldId])
  const roster = loading ? [] : data?.items ?? []
  const player = roster.find(({ id }) => id === selected) ?? roster[0]
  const today = localDay(new Date())
  const end = day && day < today ? new Date(`${day}T23:59:59.999`).getTime() : undefined

  return <>
    <form className={styles.filters} onSubmit={(event) => event.preventDefault()}>
      <label>Survivor
        <select value={player?.id ?? ''} onChange={(event) => setSelected(event.target.value)} disabled={!roster.length}>
          {!roster.length && <option value="">{loading ? 'Loading survivors…' : 'No survivors'}</option>}
          {roster.map(({ id, display_name }) => <option key={id} value={id}>{display_name}</option>)}
        </select>
      </label>
      <label>Range
        <select value={period} onChange={(event) => setPeriod(event.target.value as MetricsRange)}>
          <option value="1h">1 hour</option><option value="24h">24 hours</option><option value="7d">7 days</option>
        </select>
      </label>
      <label>Through
        <input type="date" max={today} value={day} onChange={(event) => setDay(event.target.value)} />
      </label>
      {day && <button type="button" onClick={() => setDay('')}>Use latest</button>}
      {(data?.total ?? 0) > pageSize && <div className={styles.rosterPages}>
        <button type="button" disabled={loading || offset === 0} onClick={() => setOffset(offset - pageSize)}>Previous survivors</button>
        <button type="button" disabled={loading || offset + pageSize >= (data?.total ?? 0)}
          onClick={() => setOffset(offset + pageSize)}>Next survivors</button>
      </div>}
    </form>
    <MapBackgroundControls background={background} onChange={setBackground} />
    {error && <p className={shared.error}>{error}</p>}
    {player && <SelectedMovement key={JSON.stringify([player.id, period, end])}
      player={player.id} period={period} world={worldId} end={end} background={background} />}
  </>
}

export default function MovementPage() {
  const { worldId, movementMap, loading } = useWorldView()
  return <div className={shared.page}>
    <header>
      <h1 className={shared.pageTitle}>Movement map</h1>
      <p className={shared.subtitle}>Explore recorded survivor locations in the selected world.</p>
    </header>
    {movementMap ? <MovementControls worldId={worldId} /> : !loading &&
      <p className={shared.empty}>The movement map is disabled. <Link to={worldLink('/', worldId)}>Back to dashboard</Link></p>}
  </div>
}
