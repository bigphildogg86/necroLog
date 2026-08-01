import { api } from './client'
import type { AuthState } from '@/types/auth'

export const authApi = {
  me: () => api.get<AuthState>('/auth/me'),
  login: (password: string) => api.post<{ authenticated: boolean }>('/login', { password }),
  logout: () => api.post<void>('/logout'),
}
