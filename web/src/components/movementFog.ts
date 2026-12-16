import { FOG_RADIUS_TILES, type fitCoordinates, type SurvivorTrail } from '@/lib/movement'

export function drawMovementFog(
  ctx: CanvasRenderingContext2D, mask: HTMLCanvasElement, frame: ReturnType<typeof fitCoordinates>,
  trails: SurvivorTrail[], width: number, height: number, dpr: number,
) {
  const pixelWidth = Math.round(width * dpr)
  const pixelHeight = Math.round(height * dpr)
  if (mask.width !== pixelWidth || mask.height !== pixelHeight) {
    mask.width = pixelWidth
    mask.height = pixelHeight
  }
  const layer = mask.getContext('2d')
  if (!layer) return
  layer.setTransform(dpr, 0, 0, dpr, 0, 0)
  layer.globalCompositeOperation = 'source-over'
  layer.fillStyle = '#0e171f'
  layer.fillRect(0, 0, width, height)
  layer.globalCompositeOperation = 'destination-out'
  const radius = frame.scale * FOG_RADIUS_TILES
  layer.lineWidth = radius * 2
  layer.lineCap = 'round'
  layer.lineJoin = 'round'
  const lines = new Path2D()
  const circles = new Path2D()
  for (const { tracks, logs } of trails) {
    for (const track of tracks) {
      if (!track.length) continue
      const start = frame.project(track[0])
      circles.moveTo(start.x + radius, start.y)
      circles.arc(start.x, start.y, radius, 0, Math.PI * 2)
      lines.moveTo(start.x, start.y)
      for (let i = 1; i < track.length; i++) {
        const point = frame.project(track[i])
        lines.lineTo(point.x, point.y)
      }
    }
    for (const log of logs) {
      const point = frame.project(log)
      circles.moveTo(point.x + radius, point.y)
      circles.arc(point.x, point.y, radius, 0, Math.PI * 2)
    }
  }
  layer.stroke(lines)
  layer.fill(circles)
  ctx.drawImage(mask, 0, 0, width, height)
}
