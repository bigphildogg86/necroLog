import type { MapLabel } from '@/types/necrolog'
import type { fitCoordinates } from '@/lib/movement'

export function drawMovementLabels(ctx: CanvasRenderingContext2D, labels: MapLabel[],
  frame: ReturnType<typeof fitCoordinates>, width: number, height: number) {
  const placed: { x: number; y: number; w: number; h: number; name: string }[] = []
  ctx.save()
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.lineJoin = 'round'
  ctx.strokeStyle = '#122029'
  ctx.lineWidth = 3
  for (const label of labels) {
    const road = label.kind === 'road'
    if (road && frame.scale < 0.55) continue
    const { x, y } = frame.project(label)
    if (x < 15 || x > width - 15 || y < 26 || y > height - 14) continue
    const angle = label.angle ?? 0
    ctx.font = label.kind === 'town' ? '700 15px system-ui' : road ? '600 11px system-ui' : '600 12px system-ui'
    const textWidth = ctx.measureText(label.name).width / 2 + 5
    const w = Math.abs(Math.cos(angle)) * textWidth + Math.abs(Math.sin(angle)) * 9
    const h = Math.abs(Math.sin(angle)) * textWidth + Math.abs(Math.cos(angle)) * 9
    if (x - w < 14 || x + w > width - 8 || y - h < 21 || y + h > height - 8) continue
    if (placed.some((other) =>
      (Math.abs(other.x - x) < other.w + w && Math.abs(other.y - y) < other.h + h) ||
      (other.name === label.name && Math.hypot(other.x - x, other.y - y) < 150))) continue
    placed.push({ x, y, w, h, name: label.name })
    ctx.save()
    ctx.translate(x, y)
    ctx.rotate(angle)
    ctx.fillStyle = road ? '#f5ecd1' : '#f1f6fa'
    ctx.strokeText(label.name, 0, 0)
    ctx.fillText(label.name, 0, 0)
    ctx.restore()
  }
  ctx.restore()
}
