import { useEffect, useMemo, useRef, useState, type PointerEvent } from 'react'
import { coordinateGridStep, fitCoordinates, visibleMapImage, visibleMapTiles } from '@/lib/movement'
import type { Basemap, MovementPoint } from '@/types/necrolog'
import type { MapBackground } from './MapBackgroundControls'
import styles from '@/pages/MovementPage.module.css'

const traceColor = '#68d8c5'
const logColor = '#f5bf70'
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

export default function MovementCanvas({ tracks, logs, points, selected, background, basemap, worldId, onSelect }: {
  tracks: MovementPoint[][]; logs: MovementPoint[]; points: MovementPoint[]; selected: MovementPoint;
  background: MapBackground | null;
  basemap?: Basemap; worldId: string;
  onSelect: (point: MovementPoint) => void
}) {
  const [zoom, setZoom] = useState(1)
  const [pan, setPan] = useState({ x: 0, y: 0 })
  const [size, setSize] = useState({ width: 700, height: 440 })
  const canvas = useRef<HTMLCanvasElement>(null)
  const images = useMemo(() => new Map<string, HTMLImageElement>(), [])
  const [tileVersion, setTileVersion] = useState(0)
  const [showTerrain, setShowTerrain] = useState(true)
  const drag = useRef<{ x: number; y: number; startX: number; startY: number }>()
  const { width, height } = size
  const frame = useMemo(() => fitCoordinates(points, width, height, zoom, pan), [points, width, height, zoom, pan])
  const tiles = useMemo(() => {
    if (background || !basemap || !showTerrain) return []
    return visibleMapTiles(basemap, frame, width, height).map((tile) => ({
      ...tile, url: `/api/map/tiles/${tile.level}/${tile.x}/${tile.y}?world=${encodeURIComponent(worldId)}`,
    }))
  }, [background, basemap, frame, height, showTerrain, width, worldId])
  const hasTerrain = Boolean(background || tiles.length)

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
    if (background) {
      const { bitmap, bounds } = background
      const image = visibleMapImage(bounds, frame, width, height, bitmap.width, bitmap.height)
      if (image) {
        ctx.globalAlpha = 0.68
        ctx.drawImage(bitmap, image.sx, image.sy, image.sw, image.sh, image.dx, image.dy, image.dw, image.dh)
        ctx.globalAlpha = 1
      }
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

    ctx.strokeStyle = traceColor
    ctx.lineWidth = 2
    ctx.lineCap = 'round'
    ctx.lineJoin = 'round'
    for (const track of tracks) {
      let first = true
      ctx.beginPath()
      for (const point of track) {
        if (point.at > selected.at) break
        const { x, y } = frame.project(point)
        if (first) {
          marker(ctx, x, y, 2.5, traceColor)
          ctx.beginPath()
          ctx.moveTo(x, y)
          first = false
        } else {
          ctx.lineTo(x, y)
        }
      }
      ctx.stroke()
    }
    for (const point of logs) {
      if (point.at > selected.at) break
      const { x, y } = frame.project(point)
      marker(ctx, x, y, 4, logColor, true)
    }
    const { x, y } = frame.project(selected)
    ctx.strokeStyle = '#f0f5f9'
    ctx.lineWidth = 2
    ctx.beginPath()
    ctx.arc(x, y, 8, 0, Math.PI * 2)
    ctx.stroke()
    marker(ctx, x, y, 3, selected.kind ? logColor : traceColor)
  }, [background, basemap, frame, hasTerrain, height, images, logs, selected, tiles, tileVersion, tracks, width])

  function changeZoom(multiplier: number) {
    setZoom((value) => Math.min(16, Math.max(0.25, value * multiplier)))
  }

  function endDrag(event: PointerEvent<HTMLCanvasElement>) {
    const start = drag.current
    drag.current = undefined
    if (!start || Math.hypot(event.clientX - start.x, event.clientY - start.y) > 5) return
    const rect = event.currentTarget.getBoundingClientRect()
    let nearest: MovementPoint | undefined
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
      aria-label={hasTerrain ? 'Player movement with a map background' : 'Player movement on a world tile coordinate grid'}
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
      {basemap && !background && <button type="button" aria-pressed={showTerrain}
        onClick={() => setShowTerrain((value) => !value)}>Terrain</button>}
    </div>
    <span className={styles.orientation} aria-hidden="true">X → &nbsp; Y ↓</span>
    {tiles.length > 0 && <span className={styles.attribution}>Project Zomboid · The Indie Stone</span>}
  </div>
}
