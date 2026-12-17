import { useEffect, useMemo, useRef, useState, type PointerEvent } from 'react'
import { coordinateGridStep, fitCoordinates, observationsThrough, visibleMapTiles,
  type SurvivorPoint, type SurvivorTrail } from '@/lib/movement'
import type { Basemap } from '@/types/necrolog'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { drawMovementFog } from './movementFog'
import { drawMovementLabels } from './movementLabels'
import styles from '@/pages/MovementPage.module.css'

const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 })

function marker(ctx: CanvasRenderingContext2D, x: number, y: number, size: number, color: string, log = false) {
  ctx.fillStyle = color
  ctx.beginPath()
  if (log) {
    ctx.moveTo(x, y - size)
    ctx.lineTo(x + size, y)
    ctx.lineTo(x, y + size)
    ctx.lineTo(x - size, y)
    ctx.closePath()
  } else {
    ctx.arc(x, y, size, 0, Math.PI * 2)
  }
  ctx.fill()
}

export default function MovementCanvas({ trails, points, selected, livePoints, basemap, worldId, fog, setFog, onSelect, mapLabel }: {
  trails: SurvivorTrail[]; points: SurvivorPoint[]; selected: SurvivorPoint;
  livePoints: SurvivorPoint[];
  basemap?: Basemap; worldId: string;
  fog: boolean; setFog: (value: boolean) => void;
  onSelect?: (point: SurvivorPoint) => void
  mapLabel?: string
}) {
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [size, setSize] = useState({ width: 700, height: 440 })
  const canvas = useRef<HTMLCanvasElement>(null)
  const fogMask = useRef<HTMLCanvasElement>()
  const images = useMemo(() => new Map<string, HTMLImageElement>(), [])
  const [tileVersion, setTileVersion] = useState(0)
  const [showTerrain, setShowTerrain] = useState(true)
  const [showLabels, setShowLabels] = useState(true)
  const hasLabels = basemap?.has_labels === true
  const { data: labels, error: labelError } = useFetch((signal) => hasLabels
    ? necrologApi.mapLabels(worldId, signal) : Promise.resolve(undefined), [hasLabels, worldId])
  const drag = useRef<{ x: number; y: number; startX: number; startY: number }>()
  const { width, height } = size
  const frame = useMemo(() => fitCoordinates(points, width, height, zoom, pan), [points, width, height, zoom, pan])
  const tiles = useMemo(() => {
    if (!basemap || !showTerrain) return []
    return visibleMapTiles(basemap, frame, width, height).map((tile) => ({
      ...tile, url: `/api/map/tiles/${tile.level}/${tile.x}/${tile.y}?world=${encodeURIComponent(worldId)}`,
    }))
  }, [basemap, frame, height, showTerrain, width, worldId])
  const hasTerrain = tiles.length > 0
  const visibleTrails = useMemo(() => trails.map(({ tracks, logs }) => ({
    tracks: tracks.map((track) => observationsThrough(track, selected.at)).filter((track) => track.length > 0),
    logs: observationsThrough(logs, selected.at),
  })), [trails, selected.at])

  useEffect(() => () => { images.clear() }, [images])

  useEffect(() => {
    for (const { url } of tiles) {
      if (images.has(url)) continue
      const img = new Image()
      images.set(url, img)
      img.onload = () => {
        if (images.get(url) === img) setTileVersion((value) => value + 1)
      }
      img.src = url
    }
    if (images.size > 120) {
      const visible = new Set(tiles.map(({ url }) => url))
      for (const url of images.keys()) {
        if (images.size <= 120) break
        if (!visible.has(url)) images.delete(url)
      }
    }
  }, [images, tiles])

  useEffect(() => {
    const element = canvas.current
    if (!element) return
    const observer = new ResizeObserver(([entry]) => {
      setSize({ width: entry.contentRect.width, height: entry.contentRect.height })
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    const element = canvas.current
    const ctx = element?.getContext('2d')
    if (!ctx || !element || width < 2 || height < 2) return
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    element.width = Math.round(width * dpr)
    element.height = Math.round(height * dpr)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.fillStyle = '#111c24'
    ctx.fillRect(0, 0, width, height)
    if (basemap && tiles.length) {
      const { left, top, right, bottom } = basemap.bounds
      const a = frame.project({ x: left, y: top })
      const b = frame.project({ x: right, y: bottom })
      ctx.save()
      ctx.beginPath()
      ctx.rect(a.x, a.y, b.x - a.x, b.y - a.y)
      ctx.clip()
      ctx.globalAlpha = 0.74
      for (const tile of tiles) {
        const img = images.get(tile.url)
        if (!img?.complete || !img.naturalWidth) continue
        const corner = frame.project({ x: tile.left, y: tile.top })
        const span = tile.span * frame.scale
        ctx.drawImage(img, corner.x, corner.y, span, span)
      }
      ctx.restore()
    }
    if (showLabels && labels) drawMovementLabels(ctx, labels, frame, width, height)
    if (fog) {
      fogMask.current ??= document.createElement('canvas')
      drawMovementFog(ctx, fogMask.current, frame, visibleTrails, width, height, dpr)
    }

    const low = frame.unproject({ x: 0, y: 0 })
    const high = frame.unproject({ x: width, y: height })
    const tick = coordinateGridStep(frame.scale)
    const firstX = Math.ceil(low.x / tick)
    const firstY = Math.ceil(low.y / tick)
    ctx.strokeStyle = hasTerrain ? '#9dacb644' : '#2b3e48'
    ctx.fillStyle = hasTerrain ? '#e0e9ed' : '#92a5ae'
    ctx.font = '11px monospace'
    ctx.beginPath()
    for (let i = firstX; i * tick < high.x; i++) {
      const { x } = frame.project({ x: i * tick, y: 0 })
      ctx.moveTo(x, 0)
      ctx.lineTo(x, height)
      ctx.fillText(number.format(i * tick), x + 4, 16)
    }
    for (let i = firstY; i * tick < high.y; i++) {
      const { y } = frame.project({ x: 0, y: i * tick })
      ctx.moveTo(0, y)
      ctx.lineTo(width, y)
      if (y > 30) ctx.fillText(number.format(i * tick), 5, y - 4)
    }
    ctx.stroke()

    ctx.lineWidth = 2
    ctx.lineCap = 'round'
    ctx.lineJoin = 'round'
    for (const { tracks, logs } of visibleTrails) {
      for (const track of tracks) {
        const start = frame.project(track[0])
        const color = track[0].survivor.color
        marker(ctx, start.x, start.y, 2.5, color)
        ctx.strokeStyle = color
        ctx.beginPath()
        ctx.moveTo(start.x, start.y)
        for (let i = 1; i < track.length; i++) {
          const { x, y } = frame.project(track[i])
          ctx.lineTo(x, y)
        }
        ctx.stroke()
      }
      for (const point of logs) {
        const { x, y } = frame.project(point)
        marker(ctx, x, y, 4, point.survivor.color, true)
      }
    }
    for (const point of livePoints) {
      const { x, y } = frame.project(point)
      marker(ctx, x, y, 9, '#111c24')
      ctx.strokeStyle = point.survivor.color
      ctx.lineWidth = 3
      ctx.beginPath()
      ctx.arc(x, y, 7, 0, Math.PI * 2)
      ctx.stroke()
      marker(ctx, x, y, 3, point.survivor.color)
    }
    if (!livePoints.includes(selected)) {
      const { x, y } = frame.project(selected)
      ctx.strokeStyle = '#f0f5f9'
      ctx.lineWidth = 2
      ctx.beginPath()
      ctx.arc(x, y, 8, 0, Math.PI * 2)
      ctx.stroke()
      marker(ctx, x, y, 3, selected.survivor.color, Boolean(selected.kind))
    }
  }, [basemap, fog, frame, hasTerrain, height, images, labels, livePoints, selected, showLabels, tiles, tileVersion, visibleTrails, width])

  function changeZoom(multiplier: number) {
    setZoom((value) => Math.min(16, Math.max(0.25, value * multiplier)))
  }

  function endDrag(event: PointerEvent<HTMLCanvasElement>) {
    const start = drag.current
    drag.current = undefined
    if (!onSelect || !start || Math.hypot(event.clientX - start.x, event.clientY - start.y) > 5) return
    const rect = event.currentTarget.getBoundingClientRect()
    let nearest: SurvivorPoint | undefined
    let distance = 12
    for (const point of points) {
      if (point.at > selected.at) break
      const xy = frame.project(point)
      const candidate = Math.hypot(xy.x - (event.clientX - rect.left), xy.y - (event.clientY - rect.top))
      if (candidate <= distance) {
        nearest = point
        distance = candidate
      }
    }
    if (nearest) onSelect(nearest)
  }

  return <div className={styles.canvasWrap}>
    <canvas ref={canvas} className={styles.canvas} role="img"
      aria-label={mapLabel ?? (fog ? 'Player movement with fog of war' :
        hasTerrain ? 'Player movement with a map background' : 'Player movement on a world tile coordinate grid')}
      onPointerDown={(event) => {
        event.currentTarget.setPointerCapture(event.pointerId)
        drag.current = { x: event.clientX, y: event.clientY, startX: pan.x, startY: pan.y }
      }}
      onPointerMove={(event) => {
        const start = drag.current
        if (start) setPan({ x: start.startX + event.clientX - start.x, y: start.startY + event.clientY - start.y })
      }}
      onPointerUp={endDrag}
      onPointerCancel={() => { drag.current = undefined }}
    />
    <div className={styles.mapButtons}>
      <button type="button" aria-label="Zoom in" onClick={() => changeZoom(1.5)}>+</button>
      <button type="button" aria-label="Zoom out" onClick={() => changeZoom(1 / 1.5)}>−</button>
      <button type="button" onClick={() => { setZoom(1); setPan({ x: 0, y: 0 }) }}>Fit</button>
      {basemap && <button type="button" aria-pressed={showTerrain}
        onClick={() => setShowTerrain((value) => !value)}>Terrain</button>}
      {hasLabels && <button type="button" aria-pressed={showLabels}
        onClick={() => setShowLabels((value) => !value)}>Labels</button>}
      <button type="button" aria-pressed={fog} onClick={() => setFog(!fog)}>Fog of war</button>
    </div>
    <span className={styles.orientation} aria-hidden="true">X → &nbsp; Y ↓</span>
    {tiles.length > 0 && <span className={styles.attribution}>Project Zomboid · The Indie Stone</span>}
    {labelError && <p className={styles.noData} role="status">Map labels are temporarily unavailable.</p>}
  </div>
}
