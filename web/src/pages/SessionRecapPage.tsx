import { SurvivorObservations, InjuryHistory } from '../components/SurvivorTelemetry'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { necrologApi } from '@/api/necrolog'
import { useWorldView } from '@/hooks/useWorldView'
import type { RecapPreview, ReportKind, SavedReport } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './SessionRecapPage.module.css'

const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const reportNames: Record<ReportKind, string> = {
  'session-recap': 'Session recap', 'survivor-journal': 'Survivor journal', newspaper: 'Newspaper', 'weekly-report': 'Weekly report',
  'daily-obituaries': 'Daily obituaries',
}
const timestamp = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function todayLocal() {
  const today = new Date()
  return [today.getFullYear(), today.getMonth() + 1, today.getDate()]
    .map((part) => String(part).padStart(2, '0')).join('-')
}

export default function SessionRecapPage({ canAdmin }: { canAdmin: boolean }) {
  const { worldId, active, worlds, recapPreview, loading: loadingWorld } = useWorldView()
  const world = worlds.find(({ id }) => id === (worldId ?? active?.id))
  const [kind, setKind] = useState<ReportKind>('session-recap')
  const dailyObituaries = kind === 'daily-obituaries'
  const [start, setStart] = useState(todayLocal)
  const [through, setThrough] = useState('')
  const [result, setResult] = useState<RecapPreview>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const [saved, setSaved] = useState<SavedReport[]>()
  const [savedError, setSavedError] = useState('')
  const [loadingSaved, setLoadingSaved] = useState(false)
  const request = useRef<AbortController>()
  const savedRequest = useRef<AbortController>()
  useEffect(() => () => {
    request.current?.abort()
    savedRequest.current?.abort()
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
      setResult(await necrologApi.recapPreview(world.id, kind, {
        start_date: start, through_date: dailyObituaries ? undefined : through || undefined, time_zone: timezone,
      }, controller.signal))
    } catch (err) {
      if (!controller.signal.aborted) setError(err instanceof Error ? err.message : 'Could not load recap preview.')
    } finally {
      request.current = undefined
      if (!controller.signal.aborted) setLoading(false)
    }
  }

  async function loadSaved() {
    if (!world || savedRequest.current) return
    const controller = new AbortController()
    savedRequest.current = controller
    setSavedError('')
    setLoadingSaved(true)
    try {
      setSaved(await necrologApi.savedReports(world.id, controller.signal))
    } catch (err) {
      if (!controller.signal.aborted) setSavedError(err instanceof Error ? err.message : 'Could not load saved reports.')
    } finally {
      savedRequest.current = undefined
      if (!controller.signal.aborted) setLoadingSaved(false)
    }
  }

  return <div className={shared.page}>
    <header>
      <h1 className={shared.pageTitle}>{canAdmin ? `${reportNames[kind]} preview` : 'Saved reports'}</h1>
      {recapPreview && world && <p className={shared.subtitle}>Viewing {world.name}. Use the World menu to switch worlds.</p>}
    </header>
    {!recapPreview && !loadingWorld && <p className={shared.empty}>Reports are disabled.</p>}
    {canAdmin && recapPreview && world && <form className={`${shared.card} ${shared.stack}`} onSubmit={submit}>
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
    </form>}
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
                <strong>{death.player ?? 'Unknown survivor'}</strong>
                {hours !== undefined && <> · {hours.toLocaleString()} hours survived</>}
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
        {!!result.combat_encounters?.length && <div>
          <h3>Recorded zombie encounters</h3>
          <ul>{result.combat_encounters.map((encounter, index) =>
            <li key={encounter.player + ':' + index}>
              <strong>{encounter.player}</strong> · {encounter.recorded_hits} recorded hits near ({encounter.x}, {encounter.y})
            </li>)}</ul>
          {result.combat_encounter_coverage_partial && <p className={shared.hint}>Encounter coverage is partial for this window.</p>}
        </div>}
        <SurvivorObservations records={result.survivor_activity} />
        <InjuryHistory records={result.private_injury_observations} />
        {result.movement && <div className={shared.stack}>
          <h3>Observed routes</h3>
          {result.movement.longest_observed_routes && <ul className={styles.routes}>
            {result.movement.longest_observed_routes.map((route) => <li key={route.survivor}>
              <strong>{route.survivor}</strong> · About {route.estimated_observed_distance_tiles.toLocaleString()} tiles
              <span className={shared.hint}>
                ({route.first_travel_observation.x}, {route.first_travel_observation.y}) to ({route.last_travel_observation.x}, {route.last_travel_observation.y})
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
              <strong>{entry.character_name && entry.character_name !== entry.player
                ? `${entry.character_name} (${entry.player})` : entry.player}</strong>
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
        <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{result.facts_json}</pre>
      </section>
    </div>}
    {recapPreview && world && <section className={`${shared.card} ${shared.stack}`} aria-label="Saved reports">
      <div className={shared.actions}>
        {canAdmin && <h2 className={shared.sectionTitle}>Saved reports</h2>}
        <button type="button" className={`${shared.button} ${shared.buttonGhost}`} onClick={loadSaved} disabled={loadingSaved}>
          {saved ? 'Refresh saved reports' : 'Load saved reports'}
        </button>
      </div>
      {savedError && <p className={shared.error} role="alert">{savedError}</p>}
      {saved?.length === 0 && <p className={shared.muted}>No saved reports for this world.</p>}
      {saved?.map((record) => <details key={`${record.kind}:${record.end}`}>
        <summary>{reportNames[record.kind]} · {timestamp.format(record.start)} to {timestamp.format(record.end)}</summary>
        <p className={shared.hint}>{record.kind === 'daily-obituaries' ? 'Recorded obituaries' :
          record.status === 'facts-only' ? 'Recorded highlights' : record.model}</p>
        <p className={shared.prose}>{record.body}</p>
        {canAdmin && record.facts_json && <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{record.facts_json}</pre>}
      </details>)}
    </section>}
  </div>
}
