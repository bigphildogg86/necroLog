import { worldSearch } from './worlds.ts'

type Coordinates = { x?: number; y?: number }

export type MapLocationKind = 'location' | 'death' | 'encounter'
export const mapLocationNames: Record<MapLocationKind, string> = {
  location: 'Recorded location', death: 'Death location', encounter: 'Encounter location',
}

export function hasCoordinates(point?: Coordinates | null): point is { x: number; y: number } {
  return typeof point?.x === 'number' && typeof point.y === 'number' &&
    Math.abs(point.x) <= 1_000_000 && Math.abs(point.y) <= 1_000_000
}

export function formatMapLocation(point?: Coordinates | null) {
  return hasCoordinates(point) ? `${Math.round(point.x)}, ${Math.round(point.y)}` : undefined
}

export function mapLocationLink(worldId: string, point: { x: number; y: number }, kind: MapLocationKind) {
  return `/movement?${worldSearch(worldId, {
    pin_world: worldId, pin: kind, x: String(point.x), y: String(point.y),
  })}`
}

export function readMapLocation(params: URLSearchParams, worldId?: string) {
  const legacyWorld = params.get('encounter_world')
  const pinWorld = params.get('pin_world') ?? legacyWorld
  if (!pinWorld || pinWorld !== worldId) return
  const x = Number(params.get('x')?.trim() || NaN)
  const y = Number(params.get('y')?.trim() || NaN)
  const point = { x, y }
  if (!hasCoordinates(point)) return
  const pin = params.get('pin') ?? (legacyWorld ? 'encounter' : '')
  const kind: MapLocationKind = pin === 'death' || pin === 'encounter' ? pin : 'location'
  return { worldId: pinWorld, ...point, kind }
}
