export interface OllamaSettings {
  model: string
  max_tokens: number
  timeout_seconds: number
  think: boolean
  keep_alive: string
}

export interface OllamaSettingsResponse {
  effective: OllamaSettings
  defaults: OllamaSettings
  overridden: boolean
}
