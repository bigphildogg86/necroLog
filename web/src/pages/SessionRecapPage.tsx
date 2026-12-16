import { useEffect, useRef, useState, type FormEvent } from 'react'
import { necrologApi } from '@/api/necrolog'
import { useWorldView } from '@/hooks/useWorldView'
import type { RecapPreview } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './SessionRecapPage.module.css'

const day = 24 * 60 * 60 * 1000
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone

function localInputValue(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

export default function SessionRecapPage() {
  const { worldId, active, worlds, recapPreview, loading: loadingWorld } = useWorldView()
  const world = worlds.find(({ id }) => id === (worldId ?? active?.id))
  const [start, setStart] = useState(() => localInputValue(new Date(Date.now() - day)))
  const [end, setEnd] = useState(() => localInputValue(new Date()))
  const [result, setResult] = useState<RecapPreview>()
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(false)
  const request = useRef<AbortController>()
  useEffect(() => () => request.current?.abort(), [])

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
      setResult(await necrologApi.recapPreview(world.id, {
        start: from.toISOString(), end: through.toISOString(),
      }, controller.signal))
    } catch (err) {
      if (!controller.signal.aborted) setError(err instanceof Error ? err.message : 'Could not load recap preview.')
    } finally {
      request.current = undefined
      if (!controller.signal.aborted) setLoading(false)
    }
  }

  return <div className={shared.page}>
    <header>
      <h1 className={shared.pageTitle}>Session recap preview</h1>
      {recapPreview && world && <p className={shared.subtitle}>Viewing {world.name}. Use the World menu to switch worlds.</p>}
    </header>
    {!recapPreview && !loadingWorld && <p className={shared.empty}>Session recap preview is disabled.</p>}
    {recapPreview && world && <form className={`${shared.card} ${shared.stack}`} onSubmit={submit}>
      <div className={shared.formGrid}>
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
        <button className={shared.button} type="submit" disabled={loading}>Preview recap</button>
        <span className={shared.hint}>{timezone} · Up to 31 days</span>
      </div>
    </form>}
    {loading && <p role="status">Generating recap…</p>}
    {error && <p className={shared.error} role="alert">{error}</p>}
    {result && <div className={styles.preview}>
      <section className={`${shared.card} ${shared.stack}`} aria-label="Recap result">
        <h2 className={shared.sectionTitle}>Recap</h2>
        {result.model && <span className={shared.hint}>Ollama · {result.model}</span>}
        {result.status === 'ready' && <p className={shared.prose}>{result.recap}</p>}
        {result.status === 'empty' && <p role="status">No recap events were recorded in this range. Ollama was skipped.</p>}
        {result.status === 'unavailable' && <p className={shared.warning} role="status">
          Ollama did not return a usable recap. The fact bundle is still available.
        </p>}
      </section>
      <section className={`${shared.card} ${shared.stack}`} aria-label="Recap facts">
        <h2 className={shared.sectionTitle}>{result.status === 'ready' ? 'Exact facts sent to Ollama' : 'Exact fact bundle'}</h2>
        <pre className={`${shared.pre} ${styles.facts}`} tabIndex={0}>{result.facts_json}</pre>
      </section>
    </div>}
  </div>
}
