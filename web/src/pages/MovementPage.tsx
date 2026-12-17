import { useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import MovementCanvas from '@/components/MovementCanvas'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { colorSurvivors, FOG_RADIUS_TILES, liveMovementPoints, loadSurvivorMovements,
  type MapSurvivor, type SurvivorMovement, type SurvivorTrail } from '@/lib/movement'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import type { MetricsRange, ServerStatus } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './MovementPage.module.css'

const dateTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })
const coordinate = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 })
const eventLabels: Record<string, string> = {
  'player.login': 'Login', 'player.connected': 'Connection', 'player.disconnected': 'Disconnection',
  'player.died': 'Death', 'skill.snapshot': 'Skill snapshot', 'character.created': 'Character creation',
}

function localDay(date: Date) {
  return [date.getFullYear(), date.getMonth() + 1, date.getDate()].map((part) => String(part).padStart(2, '0')).join('-')
}

function MovementView({ movements, status, fog, setFog, preview = false }: {
  movements: SurvivorMovement[]; status?: ServerStatus; fog: boolean; setFog: (value: boolean) => void; preview?: boolean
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
  const livePoints = status?.online && index === points.length - 1
    ? liveMovementPoints(trails, new Set(status.players?.map(({ id }) => id)), Date.now())
    : []

  return <>
    {movements.some(({ data }) => data.metrics === 'unavailable') &&
      <p className={shared.error}>Some Prometheus trails are unavailable. Log observations are still shown.</p>}
    {!current ? <div className={styles.noData}>No positions were recorded for the selected survivors in this interval.</div> :
      <div className={preview ? styles.preview : styles.workspace}>
        <div>
          <MovementCanvas trails={trails} points={points} selected={current} livePoints={livePoints}
            basemap={base.basemap} worldId={base.world_id} fog={fog} setFog={setFog}
            onSelect={(point) => setPosition(points.indexOf(point))} />
          {!preview && <div className={styles.replay}>
            <label htmlFor="movement-timeline">Replay observations</label>
            <input id="movement-timeline" type="range" min="0" max={points.length - 1} value={index}
              disabled={points.length < 2} aria-valuetext={dateTime.format(current.at)}
              onChange={(event) => setPosition(Number(event.target.value))} />
            <div className={styles.replayEnds}>
              <span>{dateTime.format(points[0].at)}</span>
              <span>{dateTime.format(points[points.length - 1].at)}</span>
            </div>
          </div>}
        </div>
        {preview ? <ul className={styles.previewLegend} aria-label="Survivor trail colors">
          {movements.filter(({ data }) => data.telemetry.samples || data.log_positions.length).map(({ survivor }) =>
            <li key={survivor.id} className={styles.survivor}>
              <i style={{ backgroundColor: survivor.color }} />{survivor.name}
            </li>)}
        </ul> : <aside className={styles.inspector} aria-label="Selected observation">
          <h2>Selected observation</h2>
          <span className={styles.survivor}><i style={{backgroundColor: current.survivor.color}} />{current.survivor.name}</span>
          <span className={styles.source}>{current.kind ? eventLabels[current.kind] ?? current.kind : 'Prometheus position'}</span>
          <time dateTime={new Date(current.at).toISOString()}>{dateTime.format(current.at)}</time>
          <dl className={styles.coords}>
            <div><dt>X</dt><dd>{coordinate.format(current.x)}</dd></div>
            <div><dt>Y</dt><dd>{coordinate.format(current.y)}</dd></div>
            {current.z !== undefined && <div><dt>Level</dt><dd>{coordinate.format(current.z)}</dd></div>}
          </dl>
          <ul className={styles.legend} aria-label="Survivor trail colors" tabIndex={movements.length > 12 ? 0 : undefined}>
            {movements.map(({ survivor, data }) => <li key={survivor.id}>
              <span><i style={{backgroundColor: survivor.color}} />{survivor.name}</span>
              <small>{data.telemetry.samples.toLocaleString()} trail samples · {data.log_positions.length.toLocaleString()} log markers</small>
            </li>)}
          </ul>
          <p className={styles.note}>Colored rings mark recent positions of online survivors. Use Refresh to update positions.</p>
          <p className={styles.note}>Trail lines stop at gaps in sampling. Log markers show individual recorded locations.</p>
          {fog && <p className={styles.note}>Fog reveals an estimated {FOG_RADIUS_TILES}-tile radius around observations and paths up to the replay time.</p>}
          {movements.some(({ data }) => data.telemetry.samples > data.telemetry.tracks.reduce((n, t) => n + t.length, 0)) &&
            <p className={styles.note}>Trails are sampled for display.</p>}
          {movements.some(({ data }) => data.log_limit) && <p className={styles.note}>Showing up to 600 recent log observations per survivor.</p>}
        </aside>}
      </div>}
  </>
}

const previewPeriod: MetricsRange = '24h'
const previewSize = 5
const nameSurvivor = ({ id, name, character_name }: { id: string; name: string; character_name?: string }) =>
  ({ id, name: survivorName(name, character_name) })

export function DashboardMovement({ world, status }: { world?: string; status?: ServerStatus }) {
  const [fog, setFog] = useState(true)
  const { data: roster, error: rosterError, loading: rosterLoading } =
    useFetch((signal) => necrologApi.movementSurvivors(world, previewPeriod, undefined, signal), [world])
  const survivors = useMemo(() => {
    const recent = new Set(roster?.slice(0, previewSize).map(({ id }) => id))
    return colorSurvivors((roster ?? []).map(nameSurvivor)).filter(({ id }) => recent.has(id))
  }, [roster])
  const { data, error, loading } = useFetch((signal) => loadSurvivorMovements(
    survivors, (id) => necrologApi.movement(id, previewPeriod, world, undefined, signal), signal,
  ), [survivors, world], survivors.length ? 60_000 : undefined)
  return <section className={shared.stack} aria-labelledby="dashboard-movement">
    <header className={shared.pageHeader}>
      <h2 className={shared.sectionTitle} id="dashboard-movement">Survivor movement</h2>
      <Link to={worldLink('/movement', world)}>Open movement map →</Link>
    </header>
    {(rosterError || error) && <p className={shared.error}>{rosterError || error}</p>}
    {data?.movements.length ? <MovementView movements={data.movements} status={status} fog={fog} setFog={setFog} preview />
      : <p className={shared.empty} role="status">{rosterLoading || loading ? 'Loading movement…'
        : data?.failed ? 'Movement observations could not be loaded.' : 'No movement observations to preview.'}</p>}
    {!!data?.failed && !!data.movements.length && <p className={shared.hint}>Some paths could not be loaded.</p>}
    <p className={shared.hint}>Past 24 hours · up to {previewSize} recently seen survivors</p>
  </section>
}

type MovementWindow = {
  period: MetricsRange; world?: string; end?: number;
  fog: boolean; setFog: (value: boolean) => void
}

function SelectedMovement({ survivors, period, world, end, fog, setFog }: MovementWindow & { survivors: MapSurvivor[] }) {
  // The page keys this component by survivor IDs and time window.
  const { data, error, loading, reload } = useFetch((signal) => loadSurvivorMovements(
    survivors, (id) => necrologApi.movement(id, period, world, end, signal), signal,
  ), [survivors, period, world, end])
  const { data: status, error: statusError, reload: reloadStatus } = useFetch(
    (signal) => end === undefined ? necrologApi.serverStatus(world, signal) : Promise.resolve(undefined),
    [world, end], end === undefined ? 30_000 : undefined,
  )
  return <>
    <div className={styles.mapHeader}>
      <span>{data?.movements[0]?.data.basemap ? 'World map' : 'World tile grid'}</span>
      <button type="button" onClick={() => { reload(); reloadStatus() }} disabled={loading}>Refresh</button>
    </div>
    {loading && !data && <p className={styles.noData} role="status">Loading movement…</p>}
    {error && <p className={shared.error}>{error}</p>}
    {(data?.failed ?? 0) > 0 &&
      <p className={shared.error}>Some survivor paths could not be loaded. Use Refresh to retry.</p>}
    {(data?.movements.length ?? 0) > 0 && data &&
      <MovementView movements={data.movements} status={statusError ? undefined : status ?? undefined} fog={fog} setFog={setFog} />}
  </>
}

function MovementControls({ worldId }: { worldId?: string }) {
  const [selection, setSelection] = useState<Set<string>>()
  const [fog, setFog] = useState(true)
  const [period, setPeriod] = useState<MetricsRange>('24h')
  const [day, setDay] = useState('')
  const today = localDay(new Date())
  const end = day && day < today ? new Date(`${day}T23:59:59.999`).getTime() : undefined
  const rangeKey = JSON.stringify([worldId, period, end])
  const { data, loading, error } = useFetch(
    async (signal) => ({ key: rangeKey, roster: await necrologApi.movementSurvivors(worldId, period, end, signal) }),
    [rangeKey],
  )
  const roster = data?.key === rangeKey ? data.roster : undefined
  const coloredRoster = useMemo(() => colorSurvivors((roster ?? []).map(nameSurvivor)), [roster])
  const survivors = useMemo(() => selection ? coloredRoster.filter(({ id }) => selection.has(id)) : coloredRoster,
    [coloredRoster, selection])
  const all = !!roster?.length && survivors.length === roster.length
  const selectionLabel = all ? 'All survivors'
    : survivors.length === 1 ? survivors[0].name
    : survivors.length > 1 ? `${survivors.length} selected` : 'Select survivors'

  return <>
    <form className={styles.filters} onSubmit={(event) => event.preventDefault()}>
      {roster && roster.length > 0 && <div className={styles.survivorPicker}>
        <span id="movement-survivors-label">Survivors</span>
        <details onBlur={(event) => {
          if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false
        }} onKeyDown={(event) => {
          if (event.key !== 'Escape' || !event.currentTarget.open) return
          event.currentTarget.open = false
          event.currentTarget.querySelector('summary')?.focus()
        }}>
          <summary aria-labelledby="movement-survivors-label movement-survivors-selection">
            <span id="movement-survivors-selection">{selectionLabel}</span>
          </summary>
          <div className={styles.survivorOptions}>
            <label>
              <input type="checkbox" checked={all}
                ref={(input) => { if (input) input.indeterminate = !all && survivors.length > 0 }}
                onChange={(event) => setSelection(event.target.checked ? undefined : new Set())} />
              All survivors
            </label>
            {roster.map((person) => <label key={person.id}>
              <input type="checkbox" checked={selection?.has(person.id) ?? true}
                onChange={(event) => {
                  const next = new Set(selection ?? roster.map((survivor) => survivor.id))
                  if (event.target.checked) next.add(person.id)
                  else next.delete(person.id)
                  setSelection(next)
                }} />
              {survivorName(person.name, person.character_name)}
            </label>)}
          </div>
        </details>
      </div>}
      <label>Range
        <select value={period} onChange={(event) => setPeriod(event.target.value as MetricsRange)}>
          <option value="1h">1 hour</option><option value="24h">24 hours</option><option value="7d">7 days</option>
        </select>
      </label>
      <label>Through
        <input type="date" max={today} value={day} onChange={(event) => setDay(event.target.value)} />
      </label>
      {day && <button type="button" onClick={() => setDay('')}>Use latest</button>}
    </form>
    {loading && <p className={styles.noData} role="status">Loading survivors…</p>}
    {error && <p className={shared.error}>{error}</p>}
    {roster && survivors.length === 0 && <p className={styles.noData}>
      {roster.length ? 'Select survivors to show their movement.' : 'No survivors recorded for this world.'}
    </p>}
    {survivors.length > 0 && <SelectedMovement key={JSON.stringify([worldId, survivors.map(({ id }) => id), period, end])}
        survivors={survivors} period={period} world={worldId} end={end} fog={fog} setFog={setFog} />}
  </>
}

function EncounterLocation({ worldId, x, y }: { worldId: string; x: number; y: number }) {
  const [fog, setFog] = useState(true)
  const { data: basemap, error } = useFetch((signal) => necrologApi.mapBasemap(worldId, signal), [worldId])
  const map = useMemo(() => {
    const survivor = { id: 'encounter', name: 'Encounter location', color: '#f5ab5a' }
    const marker = { x, y, at: 0, kind: 'player.zombie_attack', survivor }
    return { marker, points: [marker], trails: [{ logs: [marker], tracks: [], survivor }] }
  }, [x, y])
  return <section className={shared.stack} aria-label="Encounter location">
    <div className={styles.mapHeader}>
      <span>Recorded encounter · X {coordinate.format(x)} · Y {coordinate.format(y)}</span>
      <Link to={worldLink('/movement', worldId)}>Explore survivor trails</Link>
    </div>
    {error && <p className={shared.hint}>Map tiles are unavailable. Showing the encounter on the world tile grid.</p>}
    <MovementCanvas trails={map.trails} points={map.points} selected={map.marker} livePoints={[]}
      basemap={basemap ?? undefined} worldId={worldId} fog={fog} setFog={setFog} />
  </section>
}

export default function MovementPage() {
  const { worldId, active, movementMap, loading } = useWorldView()
  const [params] = useSearchParams()
  const focusWorld = params.get('encounter_world')
  const x = Number(params.get('x') || NaN)
  const y = Number(params.get('y') || NaN)
  const showEncounter = focusWorld && focusWorld === (worldId ?? active?.id) &&
    Math.abs(x) <= 1_000_000 && Math.abs(y) <= 1_000_000
  return <div className={shared.page}>
    <header>
      <h1 className={shared.pageTitle}>Movement map</h1>
      <p className={shared.subtitle}>Explore recorded survivor locations in the selected world.</p>
    </header>
    {movementMap ? showEncounter
      ? <EncounterLocation key={`${focusWorld}:${x}:${y}`} worldId={focusWorld} x={x} y={y} />
      : <MovementControls worldId={worldId} /> : !loading &&
      <p className={shared.empty}>The movement map is disabled. <Link to={worldLink('/', worldId)}>Back to dashboard</Link></p>}
  </div>
}
