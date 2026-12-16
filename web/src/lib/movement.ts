import type { Basemap } from '../types/necrolog'

type Point = { x: number; y: number }

export type MapBounds = { left: number; top: number; right: number; bottom: number }

export function visibleMapTiles(atlas: Basemap, view: ReturnType<typeof fitCoordinates>, width: number, height: number) {
  const level = Math.max(0, Math.min(atlas.max_level, Math.round(Math.log2(1 / view.scale))))
  const span = atlas.tile_size * 2 ** level
  const { left, top, right, bottom } = atlas.bounds
  const min = view.unproject({ x: 0, y: 0 })
  const max = view.unproject({ x: width, y: height })
  const firstX = Math.max(0, Math.floor((min.x - left) / span))
  const firstY = Math.max(0, Math.floor((min.y - top) / span))
  const lastX = Math.ceil((Math.min(max.x, right) - left) / span) - 1
  const lastY = Math.ceil((Math.min(max.y, bottom) - top) / span) - 1
  const tiles = []
  for (let y = firstY; y <= lastY; y++) {
    for (let x = firstX; x <= lastX; x++) {
      tiles.push({ level, x, y, left: left + x * span, top: top + y * span, span })
    }
  }
  return tiles
}

export function mapBounds(values: [string, string, string, string]): MapBounds | null {
  if (values.some((value) => value.trim() === '')) return null
  const [left, top, right, bottom] = values.map(Number)
  if (![left, top, right, bottom].every((value) => Number.isFinite(value) && Math.abs(value) <= 1e6) ||
    right - left < 1 || bottom - top < 1) return null
  return { left, top, right, bottom }
}

export function visibleMapImage(bounds: MapBounds, view: ReturnType<typeof fitCoordinates>,
  width: number, height: number, imageWidth: number, imageHeight: number) {
  const min = view.unproject({ x: 0, y: 0 })
  const max = view.unproject({ x: width, y: height })
  const left = Math.max(min.x, bounds.left)
  const top = Math.max(min.y, bounds.top)
  const right = Math.min(max.x, bounds.right)
  const bottom = Math.min(max.y, bounds.bottom)
  if (left >= right || top >= bottom) return null
  const topLeft = view.project({ x: left, y: top })
  const bottomRight = view.project({ x: right, y: bottom })
  const pixelsPerX = imageWidth / (bounds.right - bounds.left)
  const pixelsPerY = imageHeight / (bounds.bottom - bounds.top)
  return {
    sx: (left - bounds.left) * pixelsPerX, sy: (top - bounds.top) * pixelsPerY,
    sw: (right - left) * pixelsPerX, sh: (bottom - top) * pixelsPerY,
    dx: topLeft.x, dy: topLeft.y,
    dw: bottomRight.x - topLeft.x, dh: bottomRight.y - topLeft.y,
  }
}

export function fitCoordinates(points: Point[], width: number, height: number, zoom: number, pan: Point) {
  let minX = points[0].x
  let minY = points[0].y
  let maxX = minX
  let maxY = minY
  for (const { x, y } of points) {
    minX = Math.min(minX, x)
    minY = Math.min(minY, y)
    maxX = Math.max(maxX, x)
    maxY = Math.max(maxY, y)
  }
  const scale = Math.min(Math.max(width - 88, 1) / Math.max(maxX - minX, 64),
    Math.max(height - 88, 1) / Math.max(maxY - minY, 64)) * zoom
  const originX = (minX + maxX) / 2
  const originY = (minY + maxY) / 2
  const centerX = width / 2 + pan.x
  const centerY = height / 2 + pan.y
  return {
    scale,
    project: ({ x, y }: Point) => ({ x: centerX + (x - originX) * scale, y: centerY + (y - originY) * scale }),
    unproject: ({ x, y }: Point) => ({ x: originX + (x - centerX) / scale, y: originY + (y - centerY) / scale }),
  }
}

export function coordinateGridStep(scale: number) {
  const target = 82 / scale
  const power = 10 ** Math.floor(Math.log10(target))
  return power * ([1, 2, 5, 10].find((multiple) => multiple * power >= target) ?? 10)
}
