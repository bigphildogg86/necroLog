import type { World } from '@/types/necrolog'

export function resolveWorldView(worlds: World[] | null, worldId?: string) {
  const active = worlds?.find((world) => world.active)
  return {
    active,
    historical: Boolean(worldId && worldId !== active?.id),
    unknown: Boolean(worldId && worlds && !worlds.some((world) => world.id === worldId)),
  }
}

export function worldSearch(worldId?: string, params?: URLSearchParams | Record<string, string>) {
  const search = new URLSearchParams(params)
  if (worldId) search.set('world', worldId)
  else search.delete('world')
  return search.toString()
}

export function worldLink(path: string, worldId?: string) {
  const search = worldSearch(worldId)
  return search ? `${path}?${search}` : path
}
