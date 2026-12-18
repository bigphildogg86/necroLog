/** All timestamps from the API are epoch milliseconds. */
export type Millis = number

export interface World {
  id: string
  name: string
  active: boolean
}

export interface Stats {
  world_id?: string
  total_players: number
  online_players: number
  total_deaths: number
  total_sessions: number
  total_playtime_ms: number
  zombie_kill_leaders?: ZombieKillLeader[]
  zombie_kill_best_lives?: ZombieKillLeader[]
}

export interface ZombieKillLeader {
  player_id: string
  display_name: string
  zombie_kills: number
  recorded_deaths: number
  current_kills?: number
  best_life_kills: number
  current_character?: string
}

export interface OnlinePlayer {
  id: string
  display_name: string
  character_name?: string
  death_count: number
  total_playtime_ms: number
}

export interface ServerStatus {
  /** False until the first poll has run — distinct from being offline. */
  known: boolean
  online: boolean
  checked_at?: Millis
  player_count?: number
  latency_ms?: number
  error?: string
  players?: OnlinePlayer[]
}

export interface ServerPing {
  ts: Millis
  online: boolean
  player_count: number
}

export interface Player {
  id: string
  display_name: string
  character_name?: string
  steam_id?: string
  first_seen_at: Millis
  last_seen_at: Millis
  total_playtime_ms: number
  session_count: number
  death_count: number
  online: boolean
}

export interface Session {
  started_at: Millis
  ended_at?: Millis
  duration_ms?: number
  end_reason: string
}

export interface Skill {
  perk: string
  level: number
}

export interface Death {
  character_name?: string
  id: number
  died_at: Millis
  is_pvp: boolean
  cause?: string
  hours_alive?: number
  zombie_kills?: number
  x?: number
  y?: number
  player_id?: string
  display_name?: string
  /**
   * The generated obituary, absent when none was written — either because
   * generation is disabled, or because it failed and the death fell back to
   * the plain embed.
   */
  obituary?: string
  /**
   * The headline the obituary was announced under in Discord. Absent for a
   * death written up before the model was asked for one.
   */
  obituary_title?: string
}

export interface LearningActivity {
  player: string
  pages_read?: number
  books_finished?: number
  tv_exposure_game_seconds?: number
}

export interface LearningProfile {
  activity: LearningActivity
  books?: { type: string; title: string; page: number; length: number }[]
}

export interface SurvivorObservation {
  player: string
  observed_at: string
  kind: string
  mode?: 'on_foot' | 'driver' | 'passenger'
  perk?: string
  xp?: number
  label?: string
  media_id?: string
}

export interface InjuryObservation {
  player: string
  observed_at: string
  bites: number
  scratches: number
  bleeding: number
}

export type ActivityRow = Omit<EventRow, 'payload'> & {
  reading?: { title: string; first: number; last: number; end: Millis }
}

export type LifeTimelineEntry = { at: Millis; end?: Millis; x?: number; y?: number } & (
  | { kind: 'skill'; perk: string; level: number; previous_level: number | null }
  | { kind: 'kills'; total: number; previous_total: number | null }
  | { kind: 'reading'; title: string; pages: number; previous_pages: number; length: number }
  | { kind: 'encounter'; end: Millis; hits: number }
)

export interface LifeTimelinePage {
  items: LifeTimelineEntry[]
  offset: number
  limit: number
  has_older: boolean
  partial_encounters?: boolean
}

export interface PlayerDetail {
  likely_roadkills?: number
  zombie_kills?: ZombieKillLeader | null
  learning?: LearningProfile
  life?: {
    death_id?: number
    timeline?: LifeTimelinePage
    telemetry?: SurvivorObservation[]
    injuries?: InjuryObservation[]
    skills: Skill[]
    learning?: LearningProfile
    hours_alive?: number
    zombie_kills?: number
    likely_roadkills?: number
  } | null
  player: Player & { world_id: string }
  sessions: Session[]
  skills: Skill[]
  deaths: Death[]
}

export interface EventRow {
  id: number
  ts: Millis
  kind: string
  actor: string
  character_name?: string
  payload: string
  source: string
  x?: number
  y?: number
}

export interface IngestRun {
  id: number
  source: string
  trigger: string
  started_at: Millis
  finished_at?: Millis
  status: string
  error?: string
  events_ingested: number
}

export interface Page<T> {
  items: T[]
  total: number
}
export type MetricID = 'scrape_up' | 'players' | 'zombies' | 'memory_bytes' | 'cpu_cores'
export type MetricsRange = '1h' | '24h' | '7d'

export interface MetricSample {
  at: number
  value: number
}

export interface MetricsSnapshot {
  enabled: boolean
  world_id: string
  start?: number
  end?: number
  step?: number
  series: Partial<Record<MetricID, MetricSample[]>>
}

export interface MovementPoint {
  at: number
  x: number
  y: number
  z?: number
  kind?: string
}

export interface Movement {
  world_id: string
  player_id: string
  start: number
  end: number
  telemetry: { tracks: MovementPoint[][]; samples: number }
  metrics: 'ready' | 'disabled' | 'unavailable'
  log_positions: MovementPoint[]
  log_limit: boolean
  basemap?: Basemap
}

export interface Basemap {
  bounds: { left: number; top: number; right: number; bottom: number }
  max_level: number
  tile_size: number
  has_labels?: boolean
}

export interface MapLabel {
  name: string
  x: number
  y: number
  kind: 'town' | 'place' | 'road'
  angle?: number
}

export interface RecapEncounter {
  player: string
  first_recorded_hit: string
  last_recorded_hit: string
  recorded_hits: number
  x: number
  y: number
  z?: number
}

export interface RecapPreview {
  skill_gains?: { player: string; skill: string; at: string; level: number; previous_level?: number }[]
  combat_encounters?: RecapEncounter[]
  combat_encounter_coverage_partial?: boolean
  survivor_activity?: SurvivorObservation[]
  private_injury_observations?: InjuryObservation[]
  zombie_kills_observed_in_window?: number
  zombie_kills_by_character?: { player: string; character_name?: string; kills_observed_in_window: number; likely_roadkills?: number }[]
  world_telemetry?: WorldTelemetry['sample']
  learning_highlights?: LearningActivity[]
  facts_json: string
  status: 'ready' | 'empty' | 'unavailable'
  recap?: string
  model?: string
  recorded_deaths?: number
  death_highlights?: {
    at: string
    player?: string
    character_name?: string
    death_details?: { recorded_hours_survived?: number; x?: number; y?: number }
  }[]
  movement?: {
    partial_coverage?: boolean
    longest_observed_routes?: {
      survivor: string
      estimated_observed_distance_tiles: number
      first_travel_observation: { x: number; y: number }
      last_travel_observation: { x: number; y: number }
    }[]
  }
}

export type ReportKind = 'session-recap' | 'survivor-journal' | 'newspaper' | 'weekly-report' | 'daily-obituaries'

export interface SavedReport {
  combat_encounters?: RecapEncounter[]
  combat_encounter_coverage_partial?: boolean
  kind: ReportKind
  start: number
  end: number
  facts_json: string
  model: string
  status: 'ready' | 'facts-only'
  body: string
}

export interface WorldTelemetry {
  status: 'ready' | 'missing' | 'invalid' | 'stale'
  sample?: {
    observed_at: string
    game_time?: string
    game_date?: string
    days_since_apocalypse?: number
    temperature_c?: number
    rain?: number
    fog?: number
    snow?: number
  }
}
