export interface JobStatus {
  name: string
  interval?: string
  running: boolean
  last_started?: string
  last_error?: string
  /** Duration of the last run, in nanoseconds (Go's time.Duration). */
  last_duration_ms?: number
}

export interface VersionInfo {
  version: string
}
