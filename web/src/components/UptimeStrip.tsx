import type { ServerPing } from '@/types/necrolog'
import styles from './UptimeStrip.module.css'

interface Props {
  pings: ServerPing[]
  /** Buckets across the window. Each becomes one segment. */
  buckets?: number
  hours?: number
}

type Bucket = 'up' | 'down' | 'unknown'

/**
 * A horizontal uptime bar, one segment per time bucket.
 *
 * Buckets with no ping at all render as "unknown" rather than "down": the
 * dashboard was not running, which is not the same as the game server being
 * unreachable, and conflating them turns every deploy into a fake outage.
 */
export default function UptimeStrip({ pings, buckets = 48, hours = 24 }: Props) {
  const now = Date.now()
  const windowMs = hours * 3600_000
  const start = now - windowMs
  const bucketMs = windowMs / buckets

  const states: Bucket[] = Array.from({ length: buckets }, () => 'unknown')
  for (const ping of pings) {
    if (ping.ts < start) continue
    const idx = Math.min(buckets - 1, Math.floor((ping.ts - start) / bucketMs))
    // A single failure in a bucket marks it down: an outage is more
    // interesting than the successful polls surrounding it.
    if (!ping.online) states[idx] = 'down'
    else if (states[idx] === 'unknown') states[idx] = 'up'
  }

  const observed = states.filter((s) => s !== 'unknown')
  const upPct = observed.length
    ? Math.round((observed.filter((s) => s === 'up').length / observed.length) * 100)
    : null

  return (
    <div className={styles.wrap}>
      <div className={styles.header}>
        <span className={styles.label}>Last {hours}h</span>
        <span className={styles.pct}>
          {upPct === null ? 'no data yet' : `${upPct}% up`}
        </span>
      </div>
      <div className={styles.strip} role="img"
        aria-label={upPct === null ? 'No uptime data yet' : `${upPct} percent uptime over the last ${hours} hours`}>
        {states.map((state, i) => (
          <span key={i} className={`${styles.seg} ${styles[state]}`} />
        ))}
      </div>
    </div>
  )
}
