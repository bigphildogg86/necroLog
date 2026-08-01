import { useState, useEffect, useCallback } from 'react'
import { itemsApi } from '@/api/items'
import type { Item } from '@/types/item'

export function useItems() {
  const [items, setItems] = useState<Item[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    setLoading(true)
    setError(null)
    try {
      const data = await itemsApi.list()
      setItems(data ?? [])
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Unknown error')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => { load() }, [load])

  const createItem = useCallback(async (name: string, description: string) => {
    const created = await itemsApi.create(name, description)
    setItems(prev => [created, ...prev])
    return created
  }, [])

  const deleteItem = useCallback(async (id: string) => {
    await itemsApi.delete(id)
    setItems(prev => prev.filter(i => i.id !== id))
  }, [])

  return { items, loading, error, reload: load, createItem, deleteItem }
}
