import { useState } from 'react'
import { opsApi } from '@/api/ops'
import { necrologApi } from '@/api/necrolog'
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

function JobRow({ job, onRun }: { job: JobStatus; onRun: (name: string) => void }) {
  return (
    <tr>
      <td>{job.name}</td>
      <td>
        {job.running ? (
          <span className={`${styles.badge} ${styles.badgeInfo}`}>running</span>
        ) : job.last_error ? (
          <span className={`${styles.badge} ${styles.badgeError}`}>failed</span>
        ) : job.last_started ? (
          <span className={`${styles.badge} ${styles.badgeSuccess}`}>ok</span>
        ) : (
          <span className={styles.badge}>idle</span>
        )}
      </td>
      <td className={styles.muted}>{job.interval ?? 'manual only'}</td>
      <td className={styles.muted}>{formatJobTime(job.last_started)}</td>
      <td className={styles.num}>{formatDuration(job.last_duration_ms)}</td>
      <td className={styles.muted}>{job.last_error ?? '—'}</td>
      <td>
        <button
          className={`${styles.button} ${styles.buttonGhost}`}
          disabled={job.running}
          onClick={() => onRun(job.name)}
        >
          Run now
        </button>
      </td>
    </tr>
  )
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

      <div className={styles.tableWrap}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>Job</th>
              <th>Status</th>
              <th>Interval</th>
              <th>Last run</th>
              <th>Duration</th>
              <th>Last error</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {jobs?.map((job) => <JobRow key={job.name} job={job} onRun={run} />)}
          </tbody>
        </table>
        {!loading && jobs?.length === 0 && (
          <div className={styles.empty}>
            No background jobs registered. Set RCON_HOST and FTP_HOST to enable ingest.
          </div>
        )}
      </div>

      <PersonaEditor onChange={() => setPersonaVersion((v) => v + 1)} />
      <OllamaSettings />
      <NotificationTester personaVersion={personaVersion} />

      <div>
        <h2 className={styles.pageTitle}>Recent ingest runs</h2>
        <div className={styles.tableWrap}>
          <table className={styles.table}>
            <thead>
              <tr>
                <th>Source</th>
                <th>Status</th>
                <th>Events</th>
                <th>Started</th>
                <th>Error</th>
              </tr>
            </thead>
            <tbody>
              {runs?.map((run) => (
                <tr key={run.id}>
                  <td>{run.source}</td>
                  <td>
                    <span className={
                      run.status === 'ok'
                        ? `${styles.badge} ${styles.badgeSuccess}`
                        : run.status === 'error'
                          ? `${styles.badge} ${styles.badgeError}`
                          : `${styles.badge} ${styles.badgeInfo}`
                    }>
                      {run.status}
                    </span>
                  </td>
                  <td className={styles.num}>{run.events_ingested}</td>
                  <td className={styles.muted}>{formatTime(run.started_at)}</td>
                  <td className={styles.muted}>{run.error ?? '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
          {runs?.length === 0 && <div className={styles.empty}>No ingest runs yet.</div>}
        </div>
      </div>
    </div>
  )
}
