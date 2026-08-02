import type { Millis } from './necrolog'

/** The voice obituaries are written in, and the Discord identity they post under. */
export interface Persona {
  id: number
  name: string
  /** Discord webhook display name. Capped at 80 characters by Discord. */
  username: string
  /** Must be a publicly reachable URL — Discord fetches it itself. */
  avatar_url: string
  system_prompt: string
  active: boolean
  created_at: Millis
  updated_at: Millis
}

export interface PersonaInput {
  name: string
  username: string
  avatar_url: string
  system_prompt: string
}

/** Which webhook a test message goes to. */
export type TestTarget = 'test' | 'prod'

/**
 * What the server actually has configured. The UI disables controls from this
 * rather than letting you discover the gap by submitting the form.
 */
export interface TestConfig {
  providers: string[]
  configured_provider: string
  generation_enabled: boolean
  targets: Record<TestTarget, boolean>
  personas: Array<{ id: number; name: string; username: string; active: boolean }>
}

export interface TestObituaryRequest {
  player_id: string
  persona_id?: number
  provider?: string
  is_pvp?: boolean
  hours_alive?: number
  /** False is a dry run: generate and show, post nothing. */
  send?: boolean
  target?: TestTarget
  /** Required to post to the live channel. */
  confirm?: boolean
}

export interface TestObituaryResult {
  player_id: string
  persona: { id: number; name: string; username: string }
  prompt: string
  /** The headline the embed would carry — the model's, or a pool fallback. */
  title?: string
  body?: string
  provider?: string
  model?: string
  latency_ms: number
  /** True when generation failed and the plain embed is shown instead. */
  fallback?: boolean
  generation_error?: string
  payload?: unknown
  sent: boolean
  send_error?: string
  target?: TestTarget
}

export interface PingResult {
  sent: boolean
  send_error?: string
  target?: TestTarget
}
