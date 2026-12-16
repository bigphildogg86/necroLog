import { useEffect, useRef, useState, type FormEvent } from 'react'
import { necrologApi } from '@/api/necrolog'
import { useWorldView } from '@/hooks/useWorldView'
import type { RecapPreview, ReportKind, SavedReport } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './SessionRecapPage.module.css'

const day = 24 * 60 * 60 * 1000
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const reportNames: Record<ReportKind, string> = {
  'session-recap': 'Session recap', 'survivor-journal': 'Survivor journal', newspaper: 'Newspaper', 'weekly-report': 'Weekly report',
}
const timestamp = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function localInputValue(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

export default function SessionRecapPage() {
  const { worldId, active, worlds, recapPreview, loading: loadingWorld } = useWorldView()
  const world = worlds.find(({ id }) => id === (worldId ?? active?.id))
  const [kind, setKind] = useState<ReportKind>('session-recap')
  const [start, setStart] = useState(() => localInputValue(new Date(Date.now() - day)))
  const [end, setEnd] = useState(() => localInputValue(new Date()))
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
    const from = new Date(start)
    const through = new Date(end)
    const duration = through.getTime() - from.getTime()
    if (!(duration > 0 && duration <= 31 * day)) {
      setError('Choose a time range longer than zero and at most 31 days.')
      return
    }
    const controller = new AbortController()
    request.current = controller
    setLoading(true)
    try {
      setResult(await necrologApi.recapPreview(world.id, kind, {
        start: from.toISOString(), end: through.toISOString(),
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
      <h1 className={shared.pageTitle}>{reportNames[kind]} preview</h1>
      {recapPreview && world && <p className={shared.subtitle}>Viewing {world.name}. Use the World menu to switch worlds.</p>}
    </header>
    {!recapPreview && !loadingWorld && <p className={shared.empty}>Session recap preview is disabled.</p>}
    {recapPreview && world && <form className={`${shared.card} ${shared.stack}`} onSubmit={submit}>
      <div className={shared.formGrid}>
        <label className={shared.field}>
          <span className={shared.label}>Report type</span>
          <select className={shared.select} value={kind} disabled={loading}
            onChange={(event) => { setKind(event.target.value as ReportKind); setResult(undefined) }}>
            {Object.entries(reportNames).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
          </select>
        </label>
        <label className={shared.field}>
          <span className={shared.label}>Start</span>
          <input className={shared.input} type="datetime-local" value={start} required disabled={loading}
            onChange={(event) => { setStart(event.target.value); setResult(undefined) }} />
        </label>
        <label className={shared.field}>
          <span className={shared.label}>End</span>
          <input className={shared.input} type="datetime-local" value={end} required disabled={loading}
            onChange={(event) => { setEnd(event.target.value); setResult(undefined) }} />
        </label>
      </div>
      <div className={shared.actions}>
        <button className={shared.button} type="submit" disabled={loading}>
          {kind === 'session-recap' ? 'Preview recap' : 'Preview report'}
        </button>
        <span className={shared.hint}>{timezone} · Up to 31 days</span>
      </div>
    </form>}
    {loading && <p role="status">Generating recap…</p>}
    {error && <p className={shared.error} role="alert">{error}</p>}
    {result && <div className={styles.preview}>
      <section className={`${shared.card} ${shared.stack}`} aria-label="Recap result">
        <h2 className={shared.sectionTitle}>{reportNames[kind]}</h2>
        {result.model && <span className={shared.hint}>Ollama · {result.model}</span>}
        {result.status === 'ready' && <p className={shared.prose}>{result.recap}</p>}
        {result.status === 'empty' && <p role="status">No recap events were recorded in this range. Ollama was skipped.</p>}
        {result.status === 'unavailable' && <>
          <p className={shared.warning} role="status">Ollama did not return a usable report. Showing recorded highlights.</p>
          <p className={shared.prose}>{result.recap}</p>
        </>}
      </section>
      <section className={`${shared.card} ${shared.stack}`} aria-label="Recap facts">
        <h2 className={shared.sectionTitle}>{result.status === 'ready' ? 'Exact facts sent to Ollama' : 'Exact fact bundle'}</h2>
        <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{result.facts_json}</pre>
      </section>
    </div>}
    {recapPreview && world && <section className={`${shared.card} ${shared.stack}`} aria-label="Saved reports">
      <div className={shared.actions}>
        <h2 className={shared.sectionTitle}>Saved reports</h2>
        <button type="button" className={`${shared.button} ${shared.buttonGhost}`} onClick={loadSaved} disabled={loadingSaved}>
          {saved ? 'Refresh saved reports' : 'Load saved reports'}
        </button>
      </div>
      {savedError && <p className={shared.error} role="alert">{savedError}</p>}
      {saved?.length === 0 && <p className={shared.muted}>No saved reports for this world.</p>}
      {saved?.map((record) => <details key={`${record.kind}:${record.end}`}>
        <summary>{reportNames[record.kind]} · {timestamp.format(record.start)} to {timestamp.format(record.end)}</summary>
        <p className={shared.hint}>{record.status === 'facts-only' ? 'Recorded highlights' : record.model}</p>
        <p className={shared.prose}>{record.body}</p>
        <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{record.facts_json}</pre>
      </details>)}
    </section>}
  </div>
}
