import { SurvivorObservations, InjuryHistory } from '../components/SurvivorTelemetry'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import MapLocationLink from '@/components/MapLocationLink'
import { survivorName } from '@/lib/survivorName'
import type { RecapEncounter, RecapPreview, ReportKind } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './SessionRecapPage.module.css'

const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const reportNames: Record<ReportKind, string> = {
  'session-recap': 'Session recap', 'survivor-journal': 'Survivor journal', newspaper: 'Newspaper', 'weekly-report': 'Weekly report',
  'daily-obituaries': 'Daily obituaries',
}
const timestamp = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

const encounterTime = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })

function todayLocal() {
  const today = new Date()
  return [today.getFullYear(), today.getMonth() + 1, today.getDate()]
    .map((part) => String(part).padStart(2, '0')).join('-')
}

function EncounterCards({ encounters, partial, worldId }: {
  encounters?: RecapEncounter[]
  partial?: boolean
  worldId: string
}) {
  if (!encounters?.length) return null
  return <div className={shared.stack}>
    <h3>Recorded zombie encounters</h3>
    <ul className={styles.encounters}>
      {encounters.slice(0, 3).map(({ player, first_recorded_hit: start, last_recorded_hit: end, recorded_hits: hits, x, y }, i) => {
        const first = new Date(start)
        const last = new Date(end)
        if (!Number.isFinite(first.getTime()) || !Number.isFinite(last.getTime())) return null
        const firstLabel = encounterTime.format(first)
        const lastLabel = encounterTime.format(last)
        return <li key={`${player}:${start}:${i}`} className={styles.encounter}>
          <strong>{player}</strong>
          <span className={shared.hint}>
            <time dateTime={start}>{firstLabel}</time>
            {firstLabel !== lastLabel && <> – <time dateTime={end}>{lastLabel}</time></>}
          </span>
          <span>{hits.toLocaleString()} recorded {hits === 1 ? 'hit' : 'hits'}</span>
          <MapLocationLink point={{ x, y }} world={worldId} kind="encounter" label="View on map"
            description={`View encounter on map for ${player} at ${firstLabel}`} />
        </li>
      })}
    </ul>
    {partial && <p className={shared.hint}>Encounter coverage is partial for this window.</p>}
  </div>
}

function SavedReports({ worldId, canAdmin, historical }: { worldId: string; canAdmin: boolean; historical: boolean }) {
  const { data: saved, error, loading, reload } = useFetch(
    (signal) => necrologApi.savedReports(worldId, signal), [worldId], historical ? undefined : 60_000,
  )

  return <section className={`${shared.card} ${shared.stack}`} aria-label="Saved reports">
    <div className={shared.actions}>
      <button type="button" className={`${shared.button} ${shared.buttonGhost}`} onClick={reload} disabled={loading}>
        Refresh saved reports
      </button>
      {loading && <p className={shared.muted} role="status">{saved ? 'Refreshing saved reports…' : 'Loading saved reports…'}</p>}
    </div>
    {error && <p className={shared.error} role="alert">{error}</p>}
    {!loading && !error && saved?.length === 0 && <p className={shared.muted}>No saved reports for this world.</p>}
    {saved?.map((record) => <details key={`${record.kind}:${record.end}`}>
      <summary>{reportNames[record.kind]} · {timestamp.format(record.start)} to {timestamp.format(record.end)}</summary>
      <p className={shared.hint}>{record.kind === 'daily-obituaries' ? 'Recorded obituaries' :
        record.status === 'facts-only' ? 'Recorded highlights' : record.model}</p>
      <p className={shared.prose}>{record.body}</p>
      {record.kind === 'session-recap' && <EncounterCards encounters={record.combat_encounters}
        partial={record.combat_encounter_coverage_partial} worldId={worldId} />}
      {canAdmin && record.facts_json && <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{JSON.stringify(JSON.parse(record.facts_json), null, 2)}</pre>}
    </details>)}
  </section>
}

export default function SessionRecapPage({ canAdmin }: { canAdmin: boolean }) {
  const { worldId, active, worlds, recapPreview, historical, loading: loadingWorld } = useWorldView()
  const world = worlds.find(({ id }) => id === (worldId ?? active?.id))
  const [kind, setKind] = useState<ReportKind>('session-recap')
  const dailyObituaries = kind === 'daily-obituaries'
  const [start, setStart] = useState(todayLocal)
  const [through, setThrough] = useState('')
  const [previewResult, setResult] = useState<RecapPreview & { worldId: string }>()
  const result = previewResult?.worldId === world?.id ? previewResult : undefined
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const request = useRef<AbortController>()
  useEffect(() => () => {
    request.current?.abort()
  }, [])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!world || request.current) return
    setResult(undefined)
    setError('')
    const controller = new AbortController()
    request.current = controller
    setLoading(true)
    try {
      const report = await necrologApi.recapPreview(world.id, kind, {
        start_date: start, through_date: dailyObituaries ? undefined : through || undefined, time_zone: timezone,
      }, controller.signal)
      setResult({ ...report, worldId: world.id })
    } catch (err) {
      if (!controller.signal.aborted) setError(err instanceof Error ? err.message : 'Could not load recap preview.')
    } finally {
      request.current = undefined
      if (!controller.signal.aborted) setLoading(false)
    }
  }

  const preview = <div className={`${shared.stack} ${styles.previewTools}`}>
    <form className={shared.stack} onSubmit={submit}>
      <div className={shared.formGrid}>
        <label className={shared.field}>
          <span className={shared.label}>Report type</span>
          <select className={shared.select} value={kind} disabled={loading}
            onChange={(event) => { setKind(event.target.value as ReportKind); setResult(undefined) }}>
            {Object.entries(reportNames).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
          </select>
        </label>
        <label className={shared.field}>
          <span className={shared.label}>Date</span>
          <input className={shared.input} type="date" value={start} required disabled={loading}
            onChange={(event) => {
              setStart(event.target.value)
              if (through && through < event.target.value) setThrough('')
              setResult(undefined)
              setError('')
            }} />
        </label>
        {!dailyObituaries && <label className={shared.field}>
          <span className={shared.label}>Through (optional)</span>
          <input className={shared.input} type="date" value={through} min={start} disabled={loading}
            onChange={(event) => { setThrough(event.target.value); setResult(undefined); setError('') }} />
        </label>}
      </div>
      <div className={shared.actions}>
        <button className={shared.button} type="submit" disabled={loading}>
          {kind === 'session-recap' ? 'Preview recap' : 'Preview report'}
        </button>
        <span className={shared.hint}>{dailyObituaries ? `Full calendar day in ${timezone}` : `Full calendar days in ${timezone} · Up to 31 days`}</span>
      </div>
    </form>
    {loading && <p role="status">{dailyObituaries ? 'Loading recorded obituaries…' : 'Generating report…'}</p>}
    {error && <p className={shared.error} role="alert">{error}</p>}
    {result && <div className={styles.preview}>
      <section className={`${shared.card} ${shared.stack}`} aria-label="Recap result">
        <h2 className={shared.sectionTitle}>{reportNames[kind]}</h2>
        {result.model && <span className={shared.hint}>Ollama · {result.model}</span>}
        {result.status === 'ready' && <p className={shared.prose}>{result.recap}</p>}
        {result.status === 'empty' && <p role="status">
          {dailyObituaries ? 'No deaths were recorded on this date.' : 'No recap events were recorded in this range. Ollama was skipped.'}
        </p>}
        {result.status === 'unavailable' && <>
          <p className={shared.warning} role="status">Ollama did not return a usable report. Showing recorded highlights.</p>
          <p className={shared.prose}>{result.recap}</p>
        </>}
        {result.death_highlights && result.death_highlights.length > 0 && <div className={shared.stack}>
          <h3>Recorded deaths</h3>
          <ul className={styles.routes}>
            {result.death_highlights.map((death, index) => {
              const hours = death.death_details?.recorded_hours_survived
              return <li key={`${death.player ?? ''}-${death.at}-${index}`}>
                <strong>{survivorName(death.player, death.character_name)}</strong>
                {hours !== undefined && <> · {hours.toLocaleString()} hours survived</>}
                {' '}<MapLocationLink point={death.death_details} world={result.worldId} kind="death" label="View on map"
                  description={`View death location for ${survivorName(death.player, death.character_name)} on map`} />
              </li>
            })}
          </ul>
          {(result.recorded_deaths ?? 0) > result.death_highlights.length &&
            <p className={shared.hint}>Showing {result.death_highlights.length} of {result.recorded_deaths} recorded deaths.</p>}
        </div>}
        {!!result.skill_gains?.length && <div>
          <h3>Recorded skill changes</h3>
          <ul>{result.skill_gains.map((gain, index) =>
            <li key={gain.player + ':' + gain.skill + ':' + index}>
              <strong>{gain.player}</strong> · {gain.skill} {gain.previous_level !== undefined
                ? gain.previous_level + ' → ' + gain.level : 'level ' + gain.level}
            </li>)}</ul>
        </div>}
        <EncounterCards encounters={result.combat_encounters} partial={result.combat_encounter_coverage_partial}
          worldId={result.worldId} />
        <SurvivorObservations records={result.survivor_activity} />
        <InjuryHistory records={result.private_injury_observations} />
        {result.movement && <div className={shared.stack}>
          <h3>Observed routes</h3>
          {result.movement.longest_observed_routes && <ul className={styles.routes}>
            {result.movement.longest_observed_routes.map((route) => <li key={route.survivor}>
              <strong>{route.survivor}</strong> · About {route.estimated_observed_distance_tiles.toLocaleString()} tiles
              <span className={shared.hint}>
                <MapLocationLink point={route.first_travel_observation} world={result.worldId} />
                {' to '}
                <MapLocationLink point={route.last_travel_observation} world={result.worldId} />
              </span>
            </li>)}
          </ul>}
          {result.movement.partial_coverage && <p className={shared.hint}>Movement coverage is partial for this window.</p>}
        </div>}
        {result.world_telemetry && <div>
          <h3>Recorded world conditions</h3>
          <p>
            {[
              result.world_telemetry.game_date && 'In-game date ' + result.world_telemetry.game_date,
              result.world_telemetry.days_since_apocalypse !== undefined && result.world_telemetry.days_since_apocalypse + ' days since the apocalypse began',
              result.world_telemetry.game_time && `Game time ${result.world_telemetry.game_time}`,
              result.world_telemetry.temperature_c !== undefined && `${result.world_telemetry.temperature_c} °C`,
              result.world_telemetry.rain !== undefined && `Rain ${Math.round(result.world_telemetry.rain * 100)}%`,
              result.world_telemetry.fog !== undefined && `Fog ${Math.round(result.world_telemetry.fog * 100)}%`,
              result.world_telemetry.snow !== undefined && `Snow ${Math.round(result.world_telemetry.snow * 100)}%`,
            ].filter(Boolean).join(' · ')}
          </p>
          <p className={shared.hint}>Sampled {new Date(result.world_telemetry.observed_at).toLocaleString()}</p>
        </div>}
        {!!result.zombie_kills_by_character?.length && <div>
          <h3>Zombie kills in this window</h3>
          <p>At least {result.zombie_kills_observed_in_window?.toLocaleString()} observed across recorded lives.</p>
          <ul>
            {result.zombie_kills_by_character.map((entry, index) => <li key={`${entry.player}:${index}`}>
              <strong>{survivorName(entry.player, entry.character_name)}</strong>
              {' · '}{entry.kills_observed_in_window.toLocaleString()}
              {!!entry.likely_roadkills && <> · {entry.likely_roadkills.toLocaleString()} likely roadkill{entry.likely_roadkills === 1 ? '' : 's'} included</>}
            </li>)}
          </ul>
          <p className={shared.hint}>Counts use increases between readings inside the selected dates. The first lifetime reading is a baseline.</p>
        </div>}
        {!!result.learning_highlights?.length && <div>
          <h3>Learning &amp; Media</h3>
          <ul>
            {result.learning_highlights.map((entry, index) => <li key={`${entry.player}:${index}`}>
              <strong>{entry.player}</strong>
              {!!entry.pages_read && <> · {entry.pages_read.toLocaleString()} pages read</>}
              {!!entry.books_finished && <> · {entry.books_finished.toLocaleString()} books finished</>}
              {!!entry.tv_exposure_game_seconds && <> · About {(entry.tv_exposure_game_seconds / 60).toLocaleString(undefined, { maximumFractionDigits: 1 })} in-game minutes near a playing TV</>}
            </li>)}
          </ul>
        </div>}
      </section>
      <section className={`${shared.card} ${shared.stack}`} aria-label="Recap facts">
        <h2 className={shared.sectionTitle}>
          {dailyObituaries ? 'Obituary records used' : result.status === 'ready' ? 'Exact facts sent to Ollama' : 'Exact fact bundle'}
        </h2>
        <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{JSON.stringify(JSON.parse(result.facts_json), null, 2)}</pre>
      </section>
    </div>}
  </div>

  return <div className={`${shared.page} ${shared.reading}`}>
    <header>
      <h1 className={shared.pageTitle}>Saved reports</h1>
      {recapPreview && world && <p className={shared.subtitle}>Viewing {world.name}. Use the World menu to switch worlds.</p>}
    </header>
    {!recapPreview && !loadingWorld && <p className={shared.empty}>Reports are disabled.</p>}
    {recapPreview && world && <SavedReports key={world.id} worldId={world.id} canAdmin={canAdmin} historical={historical} />}
    {canAdmin && recapPreview && world && <details className={shared.card}>
      <summary>Generate a report preview</summary>
      {preview}
    </details>}
  </div>
}
