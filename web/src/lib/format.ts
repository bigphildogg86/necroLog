import type { Millis } from '@/types/necrolog'

export function formatPageRange(first: number, last: number): string {
  return first === last ? `page ${first.toLocaleString()}` : `pages ${first.toLocaleString()} to ${last.toLocaleString()}`
}

/** Epoch millis to a locale date-time. Zero/undefined reads as "never". */
export function formatTime(ms?: Millis): string {
  if (!ms) return 'never'
  return new Date(ms).toLocaleString()
}

export function formatDate(ms?: Millis): string {
  if (!ms) return '—'
  return new Date(ms).toLocaleDateString()
}

/** Coarse relative time. Precision below a minute is noise on a dashboard. */
export function formatRelative(ms?: Millis): string {
  if (!ms) return 'never'
  const diff = Date.now() - ms
  if (diff < 60_000) return 'just now'

  const mins = Math.floor(diff / 60_000)
  if (mins < 60) return `${mins}m ago`

  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`

  const days = Math.floor(hours / 24)
  return `${days}d ago`
}

/** Durations are shown in hours and minutes — nobody reads a dashboard in seconds. */
export function formatDuration(ms?: number): string {
  if (ms === undefined || ms === null) return '—'
  if (ms < 0) return '—'

  const mins = Math.floor(ms / 60_000)
  if (mins < 60) return `${mins}m`

  const hours = Math.floor(mins / 60)
  const rem = mins % 60
  if (hours < 24) return rem ? `${hours}h ${rem}m` : `${hours}h`

  const days = Math.floor(hours / 24)
  return `${days}d ${hours % 24}h`
}

/** In-game hours survived, which is not wall-clock time. */
export function formatSurvival(hours?: number): string {
  if (hours === undefined || hours === null) return '—'
  if (hours < 24) return `${Math.round(hours)}h`
  const days = Math.floor(hours / 24)
  const rem = Math.round(hours % 24)
  return rem ? `${days}d ${rem}h` : `${days}d`
}

export function formatNumber(n?: number): string {
  return (n ?? 0).toLocaleString()
}
