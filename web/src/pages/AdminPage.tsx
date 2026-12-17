import { useState } from 'react'
import { opsApi } from '@/api/ops'
import { necrologApi } from '@/api/necrolog'
import DataTable, { type TableColumn } from '@/components/DataTable'
import NotificationTester from '@/components/NotificationTester'
import OllamaSettings from '@/components/OllamaSettings'
import PersonaEditor from '@/components/PersonaEditor'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { formatTime } from '@/lib/format'
import type { JobStatus } from '@/types/ops'
import styles from '@/styles/shared.module.css'

/** Go's time.Duration marshals as nanoseconds. */
function formatDuration(ns?: number): string {
  if (!ns) return '—'
  const ms = ns / 1e6
  if (ms < 1000) return `${Math.round(ms)}ms`
  return `${(ms / 1000).toFixed(1)}s`
}

/** Job timestamps are RFC3339 strings, not epoch millis like the rest. */
function formatJobTime(iso?: string): string {
  if (!iso) return 'never'
  const d = new Date(iso)
  // Go marshals a zero time.Time as year 1, which means "never ran".
  if (Number.isNaN(d.getTime()) || d.getUTCFullYear() < 2000) return 'never'
  return d.toLocaleString()
}

function jobStatus(job: JobStatus) {
  return job.running ? 'running' : job.last_error ? 'failed' : formatJobTime(job.last_started) !== 'never' ? 'ok' : 'idle'
}

const jobBadge = { running: styles.badgeInfo, failed: styles.badgeError, ok: styles.badgeSuccess, idle: '' }
const secondsPerUnit: Record<string, number> = { h: 3600, m: 60, s: 1, ms: 1e-3, µs: 1e-6, ns: 1e-9 }

function intervalSeconds(interval?: string) {
  if (!interval) return undefined
  return Array.from(interval.matchAll(/(\d+(?:\.\d+)?)(ms|µs|ns|h|m|s)/g))
    .reduce((seconds, [, value, unit]) => seconds + Number(value) * secondsPerUnit[unit], 0)
}

export default function AdminPage() {
  const { reloadWorlds } = useWorldView()
  const { data: jobs, loading, error, reload } = useFetch<JobStatus[]>(() => opsApi.jobs(), [])
  const { data: version } = useFetch(() => opsApi.version(), [])
  const { data: runs, reload: reloadRuns } = useFetch(() => necrologApi.ingestRuns(), [])
  const [runError, setRunError] = useState<string | null>(null)

  // Bumped whenever a persona is saved, so the tester re-reads the list
  // instead of offering a persona that no longer exists.
  const [personaVersion, setPersonaVersion] = useState(0)

  async function run(name: string) {
    setRunError(null)
    try {
      await opsApi.runJob(name)
    } catch (e) {
      setRunError(e instanceof Error ? e.message : 'run failed')
    } finally {
      reload()
      reloadRuns()
      if (name === 'archive-import') reloadWorlds()
    }
  }

  const columns: TableColumn<JobStatus>[] = [
    { id: 'name', label: 'Job', value: (job) => job.name },
    { id: 'status', label: 'Status', value: jobStatus, cell: (job) =>
      <span className={`${styles.badge} ${jobBadge[jobStatus(job)]}`}>{jobStatus(job)}</span> },
    { id: 'interval', label: 'Interval', value: (job) => intervalSeconds(job.interval), className: styles.muted,
      cell: (job) => job.interval ?? 'manual only', search: (job) => job.interval ?? 'manual only' },
    { id: 'started', label: 'Last run', value: (job) =>
      formatJobTime(job.last_started) === 'never' ? undefined : Date.parse(job.last_started!),
      className: styles.muted, cell: (job) => formatJobTime(job.last_started), search: (job) => formatJobTime(job.last_started) },
    { id: 'duration', label: 'Duration', value: (job) => job.last_duration_ms, className: styles.num,
      cell: (job) => formatDuration(job.last_duration_ms), search: (job) => formatDuration(job.last_duration_ms) },
    { id: 'error', label: 'Last error', value: (job) => job.last_error, className: styles.muted },
    { id: 'actions', label: 'Actions', cell: (job) => <button type="button"
      className={`${styles.button} ${styles.buttonGhost}`} disabled={job.running} onClick={() => run(job.name)}>Run now</button> },
  ]

  return (
    <div className={`${styles.page} ${styles.compact}`}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>System</h1>
          <p className={styles.subtitle}>Background jobs and build info</p>
        </div>
        <button className={styles.button} onClick={reload} disabled={loading}>
          Refresh
        </button>
      </div>

      {error && <div className={styles.error}>{error}</div>}
      {runError && <div className={styles.error}>{runError}</div>}

      <div className={styles.statGrid}>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{version?.version ?? '—'}</span>
          <span className={styles.statLabel}>Build</span>
        </div>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{jobs?.length ?? 0}</span>
          <span className={styles.statLabel}>Registered jobs</span>
        </div>
      </div>

      <DataTable label="background jobs" rows={jobs} rowKey={(job) => job.name}
        columns={columns} loading={loading} empty="No background jobs registered." />

      <PersonaEditor onChange={() => setPersonaVersion((v) => v + 1)} />
      <OllamaSettings />
      <NotificationTester personaVersion={personaVersion} />

      <div>
        <h2 className={styles.pageTitle}>Recent ingest runs</h2>
        <DataTable label="recent ingest runs" rows={runs} rowKey={(run) => run.id} empty="No ingest runs yet." columns={[
          { id: 'source', label: 'Source', value: (run) => run.source },
          { id: 'status', label: 'Status', value: (run) => run.status, cell: (run) =>
            <span className={`${styles.badge} ${run.status === 'ok' ? styles.badgeSuccess :
              run.status === 'error' ? styles.badgeError : styles.badgeInfo}`}>{run.status}</span> },
          { id: 'events', label: 'Events', value: (run) => run.events_ingested, className: styles.num },
          { id: 'started', label: 'Started', value: (run) => run.started_at, className: styles.muted,
            cell: (run) => formatTime(run.started_at), search: (run) => formatTime(run.started_at) },
          { id: 'error', label: 'Error', value: (run) => run.error, className: styles.muted },
        ]} />
      </div>
    </div>
  )
}
