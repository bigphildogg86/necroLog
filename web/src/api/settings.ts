import { api } from './client'
import type { OllamaSettings, OllamaSettingsResponse } from '@/types/settings'

const path = '/settings/ollama/'

export const settingsApi = {
  ollama: () => api.get<OllamaSettingsResponse>(path),
  updateOllama: (settings: OllamaSettings) =>
    api.put<OllamaSettingsResponse>(path, settings),
  resetOllama: () => api.delete<OllamaSettingsResponse>(path),
}
