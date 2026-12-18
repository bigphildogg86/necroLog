import { createContext, useContext, type ReactNode } from 'react'
import { useSearchParams } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { resolveWorldView, worldSearch } from '@/lib/worlds'
import type { World } from '@/types/necrolog'

interface WorldView {
  worldId?: string
  active?: World
  worlds: World[]
  historical: boolean
  unknown: boolean
  movementMap: boolean
  recapPreview: boolean
  worldTelemetry: boolean
  loading: boolean
  error: string | null
  reloadWorlds: () => void
  selectWorld: (id: string) => void
}

const WorldContext = createContext<WorldView | null>(null)

export function WorldViewProvider({ children }: { children: ReactNode }) {
  const [params, setParams] = useSearchParams()
  const worldId = params.get('world') || undefined
  const { data, loading, error, reload } = useFetch(necrologApi.worlds, [], 30_000)
  const worlds = data?.items ?? []
  const selection = resolveWorldView(data?.items ?? null, worldId)

  function selectWorld(id: string) {
    setParams((previous) => worldSearch(id === selection.active?.id ? undefined : id, previous))
  }

  return (
    <WorldContext.Provider value={{
      worldId, worlds, loading, error, selectWorld, reloadWorlds: reload,
      movementMap: data?.movement_map === true, recapPreview: data?.recap_preview === true,
      worldTelemetry: data?.world_telemetry === true, ...selection,
    }}>
      {children}
    </WorldContext.Provider>
  )
}

export function useWorldView() {
  const view = useContext(WorldContext)
  if (!view) throw new Error('World view requires its provider')
  return view
}
