import { Link } from 'react-router-dom'
import { useWorldView } from '@/hooks/useWorldView'
import { formatMapLocation, hasCoordinates, mapLocationLink, mapLocationNames, type MapLocationKind } from '@/lib/mapLocation'

export default function MapLocationLink({ point, world, kind = 'location', label, description }: {
  point?: { x?: number; y?: number }
  world?: string
  kind?: MapLocationKind
  label?: string
  description?: string
}) {
  const { active, worldId, movementMap } = useWorldView()
  const mapWorld = world ?? worldId ?? active?.id
  if (!hasCoordinates(point)) return label ? null : '—'
  const coordinates = formatMapLocation(point)
  if (!movementMap || !mapWorld) return label ? null : coordinates

  return <Link to={mapLocationLink(mapWorld, point, kind)}
    aria-label={description ?? `View ${mapLocationNames[kind].toLowerCase()} ${coordinates} on map`}>
    {label ?? coordinates}
  </Link>
}
