import type { Basemap, Movement, MovementPoint } from '../types/necrolog'

type Point = { x: number; y: number }

export const FOG_RADIUS_TILES = 42
const survivorColors = ['#68d8c5', '#f5bf70', '#a8b1ff', '#f38fc0']

export type MapSurvivor = { id: string; name: string; color: string }
export type SurvivorMovement = { survivor: MapSurvivor; data: Movement }
export type SurvivorPoint = MovementPoint & { survivor: MapSurvivor }
export type SurvivorTrail = { tracks: SurvivorPoint[][]; logs: SurvivorPoint[] }

export function liveMovementPoints(
  trails: SurvivorTrail[], onlineIds: ReadonlySet<string>, now: number,
): SurvivorPoint[] {
  const oldest = now - 120_000
  return trails.flatMap(({ tracks }) => {
    let latest: SurvivorPoint | undefined
    for (const track of tracks) {
      const point = track[track.length - 1]
      if (point && point.at >= oldest && onlineIds.has(point.survivor.id) &&
        (!latest || point.at > latest.at)) latest = point
    }
    return latest ? [latest] : []
  })
}

export function colorSurvivors<T extends { id: string; name: string }>(survivors: T[]): (T & { color: string })[] {
  return [...survivors].sort((a, b) => a.id.localeCompare(b.id))
    .map((survivor, index) => ({
      ...survivor, color: survivorColors[index] ?? `hsl(${(index * 137.508) % 360} 75% 72%)`,
    }))
}

export async function loadSurvivorMovements(
  survivors: MapSurvivor[], fetchMovement: (id: string) => Promise<Movement>, signal: AbortSignal,
) {
  const movements: SurvivorMovement[] = []
  const batchSize = 4
  let failed = 0
  let lastError: unknown
  for (let offset = 0; offset < survivors.length; offset += batchSize) {
    signal.throwIfAborted()
    const batch = await Promise.allSettled(survivors.slice(offset, offset + batchSize)
      .map(async (survivor) => ({ survivor, data: await fetchMovement(survivor.id) })))
    signal.throwIfAborted()
    for (const result of batch) {
      if (result.status === 'fulfilled') {
        movements.push(result.value)
      } else {
        failed++
        lastError = result.reason
      }
    }
  }
  if (failed && !movements.length) throw lastError
  return { movements, failed }
}

export function observationsThrough<T extends { at: number }>(points: T[], until: number): T[] {
  const next = points.findIndex((point) => point.at > until)
  return next < 0 ? points : points.slice(0, next)
}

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
