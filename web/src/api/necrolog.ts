import { api } from './client'
import type {
  Death, EventRow, IngestRun, Page, Player, PlayerDetail,
  ServerPing, ServerStatus, Stats,
} from '@/types/necrolog'

function pageQuery(limit: number, offset: number): string {
  return `?limit=${limit}&offset=${offset}`
}

export const necrologApi = {
  stats: () => api.get<Stats>('/stats'),
  serverStatus: () => api.get<ServerStatus>('/server/status'),
  serverHistory: (hours = 24) => api.get<ServerPing[]>(`/server/history?hours=${hours}`),

  players: (limit = 50, offset = 0) => api.get<Page<Player>>(`/players${pageQuery(limit, offset)}`),
  player: (id: string) => api.get<PlayerDetail>(`/players/${encodeURIComponent(id)}`),

  deaths: (limit = 50, offset = 0) => api.get<Page<Death>>(`/deaths${pageQuery(limit, offset)}`),
  events: (limit = 50, offset = 0, kind?: string) =>
    api.get<Page<EventRow>>(`/events${pageQuery(limit, offset)}${kind ? `&kind=${kind}` : ''}`),

  ingestRuns: () => api.get<IngestRun[]>('/ingest/runs'),
}
