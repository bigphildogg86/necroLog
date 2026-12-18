import { useEffect, useRef, useState } from 'react'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import type { MetricID, MetricSample, MetricsRange, MetricsSnapshot } from '@/types/necrolog'
import shared from '@/styles/shared.module.css'
import styles from './WorldMetrics.module.css'

const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 })
const chartTime = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' })
const metrics: { id: MetricID; label: string; display: (value: number) => number; unit?: string }[] = [
  { id: 'players', label: 'Players online', display: (value) => value },
  { id: 'zombies', label: 'Loaded zombies', display: (value) => value },
  { id: 'memory_bytes', label: 'Server memory', display: (value) => value / 1024 ** 3, unit: 'GiB' },
  { id: 'cpu_cores', label: 'Server CPU', display: (value) => value, unit: 'cores' },
]

function formatTime(at: number) {
  return chartTime.format(at * 1000)
}

const width = 480
const height = 96
const padding = 4

function Trend({ label, points, start, end, step, unit }: {
  label: string; points: MetricSample[]; start: number; end: number; step: number; unit?: string
}) {
  const canvas = useRef<HTMLCanvasElement>(null)
  const [cursor, setCursor] = useState<number>()
  const max = Math.max(1, ...points.map(({ value }) => value))
  const nearest = cursor === undefined ? undefined : points.find((point) => Math.abs(point.at - cursor) <= step / 2)

  useEffect(() => {
    const element = canvas.current
    const ctx = element?.getContext('2d')
    if (!element || !ctx) return
    const theme = getComputedStyle(element)
    ctx.clearRect(0, 0, width, height)
    ctx.strokeStyle = theme.getPropertyValue('--color-border').trim()
    ctx.beginPath()
    for (const y of [padding, height / 2, height - padding]) {
      ctx.moveTo(0, y)
      ctx.lineTo(width, y)
    }
    ctx.stroke()
    ctx.strokeStyle = theme.color
    ctx.fillStyle = theme.color
    ctx.lineWidth = 1.75
    ctx.lineJoin = 'round'
    ctx.beginPath()
    let previous: MetricSample | undefined
    for (const point of points) {
      const x = padding + (point.at - start) / (end - start) * (width - 2 * padding)
      const y = height - padding - point.value / max * (height - 2 * padding)
      if (previous && point.at - previous.at <= step) {
        ctx.lineTo(x, y)
      } else {
        ctx.fillRect(x - 1.5, y - 1.5, 3, 3)
        ctx.moveTo(x, y)
      }
      previous = point
    }
    ctx.stroke()
  }, [points, start, end, step, max])

  return (
    <figure className={styles.trend}>
      <div className={styles.plot}>
        <canvas ref={canvas} width={width} height={height}
          role="img" aria-label={`${label} history, scale 0 to ${number.format(max)} ${unit ?? ''}`}
          onPointerMove={(event) => {
            const rect = event.currentTarget.getBoundingClientRect()
            const ratio = ((event.clientX - rect.left) / rect.width * width - padding) / (width - 2 * padding)
            setCursor(start + ratio * (end - start))
          }}
          onPointerLeave={() => setCursor(undefined)}
        />
        <div className={styles.scale} aria-hidden="true">
          <span>{number.format(max)} {unit}</span>
          <span>0</span>
        </div>
      </div>
      <figcaption className={styles.axis}>
        {nearest
          ? <span>{formatTime(nearest.at)} · {number.format(nearest.value)} {unit}</span>
          : <><span>{formatTime(start)}</span><span>{formatTime(end)}</span></>}
      </figcaption>
    </figure>
  )
}

function MetricsCards({ worldId, period, live, historical }: { worldId?: string; period: MetricsRange; live: MetricsSnapshot | null; historical: boolean }) {
  const { data, error, loading } = useFetch(
    (signal) => necrologApi.metricsHistory(period, worldId, signal), [worldId, period], historical ? undefined : 60_000,
  )
  const { start, end, step, series } = data ?? {}
  const hasHistory = metrics.some(({ id }) => (series?.[id]?.length ?? 0) > 0)

  return (
    <>
      {loading && <p className={styles.message} role="status">Loading history…</p>}
      {error && <p className={shared.error}>{error}</p>}
      {data && !hasHistory && <p className={styles.message}>No Prometheus samples for this world in the selected range.</p>}
      <div className={styles.grid}>
        {metrics.map(({ id, label, display, unit }) => {
          const current = live?.series[id]?.[0]?.value
          const points = series?.[id]?.map(({ at, value }) => ({ at, value: display(value) }))
          return (
            <div className={styles.metric} key={id}>
              <h3>{label}</h3>
              <div className={styles.value}>
                {current === undefined ? <span aria-label="No live sample">—</span> : number.format(display(current))}
                {current !== undefined && unit && <span className={styles.unit}>{unit}</span>}
              </div>
              {points?.length && start !== undefined && end && step
                ? <Trend label={label} points={points} start={start} end={end} step={step} unit={unit} />
                : hasHistory && <p className={styles.message}>No samples in this range.</p>}
            </div>
          )
        })}
      </div>
    </>
  )
}

export default function WorldMetrics({ worldId, period, setPeriod, historical }: {
  worldId?: string; period: MetricsRange; setPeriod: (period: MetricsRange) => void; historical: boolean
}) {
  const { data, error } = useFetch(
    (signal) => necrologApi.liveMetrics(worldId, signal), [worldId], historical ? undefined : 30_000,
  )

  if (!data?.enabled && !error) return null

  const live = error ? null : data
  const up = live?.series.scrape_up?.[0]?.value

  return (
    <section className={shared.card} aria-labelledby="world-metrics-title">
      <div className={styles.header}>
        <div>
          <h2 id="world-metrics-title">World metrics</h2>
          <p className={styles.message}>
            {up === 1 ? historical ? 'Latest recorded sample' : 'Live · refreshes every 30 seconds'
              : up === 0 ? 'Prometheus scrape failed'
                : 'No recent scrape for this world'}
          </p>
        </div>
        <label className={styles.period}>History
          <select value={period} onChange={(event) => setPeriod(event.target.value as MetricsRange)}>
            <option value="1h">Last hour</option>
            <option value="24h">Last 24 hours</option>
            <option value="7d">Last 7 days</option>
          </select>
        </label>
      </div>
      {error && <p className={shared.error}>{error}</p>}
      <MetricsCards key={period} worldId={worldId} period={period} live={live} historical={historical} />
    </section>
  )
}
