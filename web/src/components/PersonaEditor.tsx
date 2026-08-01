import { useEffect, useState } from 'react'
import { personaApi } from '@/api/obituary'
import { useFetch } from '@/hooks/useFetch'
import type { Persona, PersonaInput } from '@/types/obituary'
import styles from '@/styles/shared.module.css'

const EMPTY: PersonaInput = { name: '', username: '', avatar_url: '', system_prompt: '' }

function toInput(p: Persona): PersonaInput {
  return {
    name: p.name,
    username: p.username,
    avatar_url: p.avatar_url,
    system_prompt: p.system_prompt,
  }
}

/**
 * Editor for the voices obituaries are written in.
 *
 * Personas live in the database rather than in config because a persona is
 * content, not a secret — tuning the voice should not be a redeploy.
 */
export default function PersonaEditor({ onChange }: { onChange?: () => void }) {
  const { data, loading, error, reload } = useFetch(() => personaApi.list(), [])
  const personas = data?.items ?? []

  const [selectedId, setSelectedId] = useState<number | 'new'>('new')
  const [draft, setDraft] = useState<PersonaInput>(EMPTY)
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState<string | null>(null)
  const [failure, setFailure] = useState<string | null>(null)
  const [avatarBroken, setAvatarBroken] = useState(false)

  // Land on the active persona once the list arrives: it is the one being
  // used, so it is the one you most likely came here to edit.
  useEffect(() => {
    if (selectedId !== 'new' || personas.length === 0 || draft !== EMPTY) return
    const active = personas.find((p) => p.active) ?? personas[0]
    setSelectedId(active.id)
    setDraft(toInput(active))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data])

  function select(value: string) {
    setMessage(null)
    setFailure(null)
    setAvatarBroken(false)
    if (value === 'new') {
      setSelectedId('new')
      setDraft(EMPTY)
      return
    }
    const id = Number(value)
    const found = personas.find((p) => p.id === id)
    setSelectedId(id)
    setDraft(found ? toInput(found) : EMPTY)
  }

  function set<K extends keyof PersonaInput>(key: K, value: PersonaInput[K]) {
    setDraft((d) => ({ ...d, [key]: value }))
    if (key === 'avatar_url') setAvatarBroken(false)
  }

  async function act(label: string, fn: () => Promise<unknown>) {
    setBusy(true)
    setMessage(null)
    setFailure(null)
    try {
      await fn()
      setMessage(label)
      reload()
      onChange?.()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'request failed')
    } finally {
      setBusy(false)
    }
  }

  const save = () =>
    act('Saved.', async () => {
      if (selectedId === 'new') {
        const created = await personaApi.create(draft)
        setSelectedId(created.id)
      } else {
        await personaApi.update(selectedId, draft)
      }
    })

  const selected = selectedId === 'new' ? null : personas.find((p) => p.id === selectedId)

  return (
    <section className={styles.card}>
      <div className={styles.stack}>
        <div className={styles.pageHeader}>
          <div>
            <h2 className={styles.sectionTitle}>Announcer persona</h2>
            <p className={styles.subtitle}>
              Who writes the obituary, and the name and avatar it is posted under.
            </p>
          </div>
          {selected?.active && (
            <span className={`${styles.badge} ${styles.badgeSuccess}`}>Active</span>
          )}
        </div>

        {error && <div className={styles.error}>{error}</div>}
        {failure && <div className={styles.error}>{failure}</div>}
        {message && <div className={styles.success}>{message}</div>}

        <div className={styles.field}>
          <label className={styles.label} htmlFor="persona-select">Persona</label>
          <select
            id="persona-select"
            className={styles.select}
            value={String(selectedId)}
            onChange={(e) => select(e.target.value)}
            disabled={loading || busy}
          >
            {personas.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
                {p.active ? ' — active' : ''}
              </option>
            ))}
            <option value="new">+ New persona…</option>
          </select>
        </div>

        <div className={styles.formGrid}>
          <div className={styles.field}>
            <label className={styles.label} htmlFor="persona-name">Name</label>
            <input
              id="persona-name"
              className={styles.input}
              value={draft.name}
              onChange={(e) => set('name', e.target.value)}
              placeholder="The Chronicler"
              disabled={busy}
            />
            <span className={styles.hint}>Label used here, in the admin UI.</span>
          </div>

          <div className={styles.field}>
            <label className={styles.label} htmlFor="persona-username">Discord name</label>
            <input
              id="persona-username"
              className={styles.input}
              value={draft.username}
              onChange={(e) => set('username', e.target.value)}
              placeholder="Defaults to the name above"
              disabled={busy}
            />
            <span className={styles.hint}>Shown on the message. Max 80 characters.</span>
          </div>

          <div className={`${styles.field} ${styles.fieldWide}`}>
            <label className={styles.label} htmlFor="persona-avatar">Avatar URL</label>
            <div className={styles.actions}>
              {draft.avatar_url && !avatarBroken ? (
                <img
                  className={styles.avatarPreview}
                  src={draft.avatar_url}
                  alt=""
                  onError={() => setAvatarBroken(true)}
                />
              ) : (
                <div className={styles.avatarPreview} aria-hidden="true" />
              )}
              <input
                id="persona-avatar"
                className={styles.input}
                value={draft.avatar_url}
                onChange={(e) => set('avatar_url', e.target.value)}
                placeholder="https://example.com/announcer.png"
                disabled={busy}
              />
            </div>
            <span className={styles.hint}>
              Must be publicly reachable — Discord fetches it itself, so a private or
              localhost URL silently yields an avatar-less message.
              {avatarBroken && ' This URL did not load in your browser either.'}
            </span>
          </div>

          <div className={`${styles.field} ${styles.fieldWide}`}>
            <label className={styles.label} htmlFor="persona-prompt">System prompt</label>
            <textarea
              id="persona-prompt"
              className={styles.textarea}
              value={draft.system_prompt}
              onChange={(e) => set('system_prompt', e.target.value)}
              placeholder="You are the Chronicler, who records the deaths of survivors…"
              disabled={busy}
            />
            <span className={styles.hint}>
              The death's details are supplied separately as data, so write about voice
              and length here rather than about the facts.
            </span>
          </div>
        </div>

        <div className={styles.actions}>
          <button className={styles.button} onClick={save} disabled={busy}>
            {selectedId === 'new' ? 'Create' : 'Save'}
          </button>

          {selected && !selected.active && (
            <button
              className={`${styles.button} ${styles.buttonGhost}`}
              disabled={busy}
              onClick={() => act('Activated.', () => personaApi.activate(selected.id))}
            >
              Make active
            </button>
          )}

          {selected && (
            <button
              className={`${styles.button} ${styles.buttonGhost}`}
              disabled={busy}
              onClick={() =>
                act('Deleted.', async () => {
                  await personaApi.remove(selected.id)
                  setSelectedId('new')
                  setDraft(EMPTY)
                })
              }
            >
              Delete
            </button>
          )}
        </div>

        <p className={styles.hint}>
          Editing a persona does not rewrite obituaries already posted — those record what
          actually went out. Use Regenerate on a specific death to re-run it.
        </p>
      </div>
    </section>
  )
}
