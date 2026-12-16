import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import MovementCanvas from '@/components/MovementCanvas'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { colorSurvivors, FOG_RADIUS_TILES, MAX_MAP_SURVIVORS, type MapSurvivor, type SurvivorTrail } from '@/lib/movement'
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

type SurvivorMovement = { survivor: MapSurvivor; data: Movement }

function MovementView({ movements, fog, setFog }: {
  movements: SurvivorMovement[]; fog: boolean; setFog: (value: boolean) => void
}) {
  const trails = useMemo<SurvivorTrail[]>(() => movements.map(({ survivor, data }) => ({
    tracks: data.telemetry.tracks.map((track) => track.map((point) => ({ ...point, survivor }))),
    logs: data.log_positions.map((point) => ({ ...point, survivor })),
  })), [movements])
  const points = useMemo(() => trails.flatMap(({ tracks, logs }) => [...tracks.flat(), ...logs])
    .sort((a, b) => a.at - b.at), [trails])
  const [position, setPosition] = useState<number>()
  const index = Math.min(position ?? points.length - 1, points.length - 1)
  const current = points[index]
  const base = movements[0].data

  return <>
    {movements.some(({ data }) => data.metrics === 'unavailable') &&
      <p className={shared.error}>Some Prometheus trails are unavailable. Log observations are still shown.</p>}
    {!current ? <div className={styles.noData}>No positions were recorded for the selected survivors in this interval.</div> :
      <div className={styles.workspace}>
        <div>
          <MovementCanvas trails={trails} points={points} selected={current}
            basemap={base.basemap} worldId={base.world_id} fog={fog} setFog={setFog}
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
          <span className={styles.survivor}><i style={{backgroundColor: current.survivor.color}} />{current.survivor.name}</span>
          <span className={styles.source}>{current.kind ? eventLabels[current.kind] ?? current.kind : 'Prometheus position'}</span>
          <time dateTime={new Date(current.at).toISOString()}>{dateTime.format(current.at)}</time>
          <dl className={styles.coords}>
            <div><dt>X</dt><dd>{coordinate.format(current.x)}</dd></div>
            <div><dt>Y</dt><dd>{coordinate.format(current.y)}</dd></div>
            {current.z !== undefined && <div><dt>Level</dt><dd>{coordinate.format(current.z)}</dd></div>}
          </dl>
          <ul className={styles.legend} aria-label="Survivor trail colors">
            {movements.map(({ survivor, data }) => <li key={survivor.id}>
              <span><i style={{backgroundColor: survivor.color}} />{survivor.name}</span>
              <small>{data.telemetry.samples.toLocaleString()} trail samples · {data.log_positions.length.toLocaleString()} log markers</small>
            </li>)}
          </ul>
          <p className={styles.note}>Trail lines stop at gaps in sampling. Log markers show individual recorded locations.</p>
          {fog && <p className={styles.note}>Fog reveals an estimated {FOG_RADIUS_TILES}-tile radius around observations and paths up to the replay time.</p>}
          {movements.some(({ data }) => data.telemetry.samples > data.telemetry.tracks.reduce((n, t) => n + t.length, 0)) &&
            <p className={styles.note}>Trails are sampled for display.</p>}
          {movements.some(({ data }) => data.log_limit) && <p className={styles.note}>Showing up to 600 recent log observations per survivor.</p>}
        </aside>
      </div>}
  </>
}

function SelectedMovement({ survivors, period, world, end, fog, setFog }: {
  survivors: MapSurvivor[]; period: MetricsRange; world?: string; end?: number;
  fog: boolean; setFog: (value: boolean) => void
}) {
  // The page keys this component by survivor IDs and time window.
  const { data, error, loading, reload } = useFetch(() => Promise.all(survivors.map(async (survivor) => ({
    survivor, data: await necrologApi.movement(survivor.id, period, world, end),
  }))), [survivors, period, world, end])
  return <>
    <div className={styles.mapHeader}>
      <span>{data?.[0]?.data.basemap ? 'World map' : 'World tile grid'}</span>
      <button type="button" onClick={reload} disabled={loading}>Refresh</button>
    </div>
    {loading && !data && <p className={styles.noData} role="status">Loading movement…</p>}
    {error && <p className={shared.error}>{error}</p>}
    {data && <MovementView movements={data} fog={fog} setFog={setFog} />}
  </>
}

function MovementControls({ worldId }: { worldId?: string }) {
  const [offset, setOffset] = useState(0)
  const [selected, setSelected] = useState('')
  const [compared, setCompared] = useState<string[]>([])
  const [fog, setFog] = useState(false)
  const [period, setPeriod] = useState<MetricsRange>('24h')
  const [day, setDay] = useState('')
  const { data, loading, error } = useFetch(() => necrologApi.players(pageSize, offset, worldId), [offset, worldId])
  const roster = useMemo(() => loading ? [] : data?.items ?? [], [data, loading])
  const player = roster.find(({ id }) => id === selected) ?? roster[0]
  const survivors = useMemo(() => colorSurvivors(roster
    .filter(({ id }) => id === player?.id || compared.includes(id))
    .map(({ id, display_name }) => ({ id, name: display_name }))), [roster, player, compared])
  const today = localDay(new Date())
  const end = day && day < today ? new Date(`${day}T23:59:59.999`).getTime() : undefined

  return <>
    <form className={styles.filters} onSubmit={(event) => event.preventDefault()}>
      <label>Survivor
        <select value={player?.id ?? ''} onChange={(event) => {
          const next = event.target.value
          setSelected(next)
          setCompared((ids) => ids.filter((id) => id !== next))
        }} disabled={!roster.length}>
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
        <button type="button" disabled={loading || offset === 0}
          onClick={() => { setCompared([]); setOffset(offset - pageSize) }}>Previous survivors</button>
        <button type="button" disabled={loading || offset + pageSize >= (data?.total ?? 0)}
          onClick={() => { setCompared([]); setOffset(offset + pageSize) }}>Next survivors</button>
      </div>}
    </form>
    {roster.length > 1 && <details className={styles.comparePanel}>
      <summary>Compare survivors{survivors.length > 1 && <span> · {survivors.length} shown</span>}</summary>
      <div className={styles.compareChoices}>
        {roster.filter(({ id }) => id !== player?.id).map(({ id, display_name }) => {
          const checked = compared.includes(id)
          return <label key={id}>
            <input type="checkbox" checked={checked} disabled={!checked && survivors.length >= MAX_MAP_SURVIVORS}
              onChange={(event) => {
                const include = event.target.checked
                setCompared((ids) => include ? [...ids, id] : ids.filter((item) => item !== id))
              }} />
            {display_name}
          </label>
        })}
      </div>
    </details>}
    {error && <p className={shared.error}>{error}</p>}
    {survivors.length > 0 && <SelectedMovement key={JSON.stringify([survivors.map(({ id }) => id), period, end])}
      survivors={survivors} period={period} world={worldId} end={end} fog={fog} setFog={setFog} />}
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
