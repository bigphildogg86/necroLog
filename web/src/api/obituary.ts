import { api } from './client'
import type {
  Persona, PersonaInput, PingResult, TestConfig, TestObituaryRequest,
  TestObituaryResult, TestTarget,
} from '@/types/obituary'

export const personaApi = {
  list: () => api.get<{ items: Persona[] }>('/personas'),
  create: (body: PersonaInput) => api.post<Persona>('/personas', body),
  update: (id: number, body: PersonaInput) => api.put<Persona>(`/personas/${id}`, body),
  activate: (id: number) => api.post<Persona>(`/personas/${id}/activate`),
  remove: (id: number) => api.delete(`/personas/${id}`),
}

export const testApi = {
  config: () => api.get<TestConfig>('/test/config'),
  obituary: (body: TestObituaryRequest) => api.post<TestObituaryResult>('/test/obituary', body),
  ping: (target: TestTarget, confirm = false) =>
    api.post<PingResult>('/test/ping', { target, confirm }),

  /**
   * Clears a death's obituary so the obituary-generate job rewrites it on its
   * next run. Deleting the row rather than blanking it also resets the attempt
   * count, which is what makes this useful after a run of failures.
   */
  regenerate: (deathId: number) =>
    api.post<{ death_id: number; status: string }>(`/deaths/${deathId}/obituary/regenerate`),
}
