import { api } from './client'
import { worldSearch } from '@/lib/worlds'
import { tableParams, type TableQuery } from '@/lib/tableQuery'
import type {
  ActivityRow, Basemap, Death, IngestRun, Page, Player, PlayerDetail,
  MapLabel, MetricsRange, MetricsSnapshot, Movement, RecapPreview, ReportKind, SavedReport, ServerPing, ServerStatus, Stats, World, WorldTelemetry,
} from '@/types/necrolog'

function query(world?: string, params: Record<string, string> = {}): string {
  const search = worldSearch(world, params)
  return search ? `?${search}` : ''
}

function pageParams(limit: number, offset: number) {
  return { limit: String(limit), offset: String(offset) }
}

export const necrologApi = {
  worlds: (signal?: AbortSignal) => api.get<{ items: World[]; movement_map?: boolean; recap_preview?: boolean; world_telemetry?: boolean }>('/worlds', signal),
  recapPreview: (world: string, kind: ReportKind,
    window: { start_date: string; through_date?: string; time_zone: string }, signal: AbortSignal) =>
    api.post<RecapPreview>(`/reports/session-recap/preview${query(world, { kind })}`, window, signal),
  savedReports: (world: string, signal: AbortSignal) => api.get<SavedReport[]>(`/reports/history${query(world)}`, signal),
  worldTelemetry: (world: string | undefined, signal: AbortSignal) =>
    api.get<WorldTelemetry>(`/server/world-telemetry${query(world)}`, signal),
  stats: (world?: string, signal?: AbortSignal) => api.get<Stats>(`/stats${query(world)}`, signal),
  serverStatus: (world?: string, signal?: AbortSignal) => api.get<ServerStatus>(`/server/status${query(world)}`, signal),
  serverHistory: (hours = 24, world?: string, signal?: AbortSignal) =>
    api.get<ServerPing[]>(`/server/history${query(world, { hours: String(hours) })}`, signal),
  liveMetrics: (world?: string, signal?: AbortSignal) => api.get<MetricsSnapshot>(`/server/metrics/live${query(world)}`, signal),
  metricsHistory: (period: MetricsRange, world?: string, signal?: AbortSignal) =>
    api.get<MetricsSnapshot>(`/server/metrics/history${query(world, { range: period })}`, signal),

  players: (limit = 50, offset = 0, world?: string, table?: TableQuery, signal?: AbortSignal) =>
    api.get<Page<Player>>(`/players${query(world, { ...pageParams(limit, offset), ...tableParams(table) })}`, signal),
  player: (id: string, world?: string, life?: string, timelineOffset = 0, signal?: AbortSignal) =>
    api.get<PlayerDetail>(`/players/${encodeURIComponent(id)}${query(world, life
      ? { life, ...(timelineOffset ? { timeline_offset: String(timelineOffset) } : {}) } : undefined)}`, signal),
  movementSurvivors: (world: string | undefined, period: MetricsRange, end: number | undefined, signal: AbortSignal) =>
    api.get<{ id: string; name: string; character_name?: string }[]>(`/map/survivors${query(world, {
      range: period, ...(end !== undefined ? { end: String(end) } : {}),
    })}`, signal),
  mapBasemap: (world: string, signal: AbortSignal) => api.get<Basemap | null>(`/map/basemap${query(world)}`, signal),
  mapLabels: (world: string, signal: AbortSignal) => api.get<MapLabel[]>(`/map/labels${query(world)}`, signal),
  movement: (id: string, period: MetricsRange, world?: string, end?: number, signal?: AbortSignal) =>
    api.get<Movement>(`/players/${encodeURIComponent(id)}/movement${query(world, {
      range: period, ...(end !== undefined ? { end: String(end) } : {}),
    })}`, signal),

  deaths: (limit = 50, offset = 0, world?: string, death?: string, table?: TableQuery, signal?: AbortSignal) =>
    api.get<Page<Death>>(`/deaths${query(world, death ? { death } : { ...pageParams(limit, offset), ...tableParams(table) })}`, signal),
  activity: (limit = 50, offset = 0, kind?: string, world?: string, table?: TableQuery, signal?: AbortSignal) =>
    api.get<Page<ActivityRow>>(`/activity${query(world, {
      ...pageParams(limit, offset), ...(kind ? { kind } : {}), ...tableParams(table),
    })}`, signal),

  ingestRuns: () => api.get<IngestRun[]>('/ingest/runs'),
}
