import { api } from './client'
import type { Item } from '@/types/item'

export const itemsApi = {
  list: () => api.get<Item[]>('/items'),

  get: (id: string) => api.get<Item>(`/items/${id}`),

  create: (name: string, description = '') =>
    api.post<Item>('/items', { name, description }),

  update: (id: string, name: string, description = '') =>
    api.put<Item>(`/items/${id}`, { name, description }),

  delete: (id: string) => api.delete(`/items/${id}`),
}
