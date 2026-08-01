import { useState } from 'react'
import { useItems } from '@/hooks/useItems'
import styles from './ItemsPage.module.css'

export default function ItemsPage() {
  const { items, loading, error, createItem, deleteItem } = useItems()
  const [newName, setNewName] = useState('')
  const [newDescription, setNewDescription] = useState('')
  const [creating, setCreating] = useState(false)

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!newName.trim()) return
    setCreating(true)
    try {
      await createItem(newName.trim(), newDescription.trim())
      setNewName('')
      setNewDescription('')
    } finally {
      setCreating(false)
    }
  }

  return (
    <div>
      <div className={styles.header}>
        <h1 className={styles.title}>Items</h1>
        <form onSubmit={handleCreate} className={styles.createForm}>
          <input
            className={styles.input}
            type="text"
            placeholder="Name…"
            value={newName}
            onChange={e => setNewName(e.target.value)}
          />
          <input
            className={styles.input}
            type="text"
            placeholder="Description…"
            value={newDescription}
            onChange={e => setNewDescription(e.target.value)}
          />
          <button className={styles.btn} type="submit" disabled={creating || !newName.trim()}>
            {creating ? 'Creating…' : 'New Item'}
          </button>
        </form>
      </div>

      {error && <p className={styles.error}>{error}</p>}
      {loading && <p className={styles.muted}>Loading…</p>}

      {!loading && items.length === 0 && (
        <p className={styles.muted}>No items yet. Create one above.</p>
      )}

      <div className={styles.grid}>
        {items.map(item => (
          <div key={item.id} className={styles.card}>
            <div className={styles.cardBody}>
              <h2 className={styles.itemName}>{item.name}</h2>
              {item.description && <p className={styles.itemDescription}>{item.description}</p>}
              <p className={styles.itemDate}>
                {new Date(item.updated_at).toLocaleDateString()}
              </p>
            </div>
            <div className={styles.cardFooter}>
              <button
                className={styles.deleteBtn}
                onClick={() => confirm(`Delete "${item.name}"?`) && deleteItem(item.id)}
              >
                Delete
              </button>
            </div>
          </div>
        ))}
      </div>
    </div>
  )
}
