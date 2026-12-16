import { useEffect, useState } from 'react'
import { settingsApi } from '@/api/settings'
import { useFetch } from '@/hooks/useFetch'
import type { OllamaSettings as OllamaSettingsValue } from '@/types/settings'
import styles from '@/styles/shared.module.css'

export default function OllamaSettings() {
  const { data, loading, error, reload } = useFetch(() => settingsApi.ollama(), [])
  const [form, setForm] = useState<OllamaSettingsValue | null>(null)
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<string | null>(null)
  const [saved, setSaved] = useState<string | null>(null)

  useEffect(() => {
    if (data) setForm(data.effective)
  }, [data])

  function change<K extends keyof OllamaSettingsValue>(key: K, value: OllamaSettingsValue[K]) {
    setForm((current) => current ? { ...current, [key]: value } : current)
    setSaved(null)
  }

  async function save() {
    if (!form) return
    setBusy(true)
    setFailure(null)
    setSaved(null)
    try {
      const result = await settingsApi.updateOllama(form)
      setForm(result.effective)
      setSaved('Ollama settings saved. New generations will use them immediately.')
      reload()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'save failed')
    } finally {
      setBusy(false)
    }
  }

  async function reset() {
    setBusy(true)
    setFailure(null)
    setSaved(null)
    try {
      const result = await settingsApi.resetOllama()
      setForm(result.effective)
      setSaved('Restored the environment defaults.')
      reload()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'reset failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className={styles.card}>
      <div className={styles.stack}>
        <div>
          <h2 className={styles.sectionTitle}>Ollama provider</h2>
          <p className={styles.subtitle}>
            Tune local generation without rebuilding the container. The model must already
            be installed in Ollama; necroLog will not pull it automatically.
          </p>
        </div>

        {error && <div className={styles.error}>{error}</div>}
        {failure && <div className={styles.error}>{failure}</div>}
        {saved && <div className={styles.success}>{saved}</div>}

        {form && (
          <>
            <div className={styles.formGrid}>
              <div className={styles.field}>
                <label className={styles.label} htmlFor="ollama-model">Model name</label>
                <input
                  id="ollama-model"
                  className={styles.input}
                  value={form.model}
                  onChange={(e) => change('model', e.target.value)}
                  placeholder="qwen3.5:9b"
                  disabled={busy}
                />
                <span className={styles.hint}>For example: qwen3.5:9b or qwen3:8b.</span>
              </div>

              <div className={styles.field}>
                <label className={styles.label} htmlFor="ollama-tokens">Maximum output tokens</label>
                <input
                  id="ollama-tokens"
                  className={styles.input}
                  type="number"
                  min="1"
                  value={form.max_tokens}
                  onChange={(e) => change('max_tokens', Number(e.target.value))}
                  disabled={busy}
                />
                <span className={styles.hint}>Short obituaries usually need 256–512.</span>
              </div>

              <div className={styles.field}>
                <label className={styles.label} htmlFor="ollama-timeout">Request timeout (seconds)</label>
                <input
                  id="ollama-timeout"
                  className={styles.input}
                  type="number"
                  min="10"
                  max="600"
                  value={form.timeout_seconds}
                  onChange={(e) => change('timeout_seconds', Number(e.target.value))}
                  disabled={busy}
                />
                <span className={styles.hint}>10–600 seconds, including cold model loading.</span>
              </div>

              <div className={styles.field}>
                <label className={styles.label} htmlFor="ollama-keep-alive">Keep model loaded</label>
                <input
                  id="ollama-keep-alive"
                  className={styles.input}
                  value={form.keep_alive}
                  onChange={(e) => change('keep_alive', e.target.value)}
                  placeholder="10m"
                  disabled={busy}
                />
                <span className={styles.hint}>A duration such as 10m, 0 to unload, or -1 indefinitely.</span>
              </div>

              <div className={styles.field}>
                <span className={styles.label}>Reasoning</span>
                <label className={styles.checkboxRow}>
                  <input
                    type="checkbox"
                    checked={form.think}
                    onChange={(e) => change('think', e.target.checked)}
                    disabled={busy}
                  />
                  Enable model thinking
                </label>
                <span className={styles.hint}>Usually slower and unnecessary for short obituaries.</span>
              </div>
            </div>

            <div className={styles.actions}>
              <button className={styles.button} onClick={save} disabled={busy || loading}>
                Save Ollama settings
              </button>
              <button
                className={`${styles.button} ${styles.buttonGhost}`}
                onClick={reset}
                disabled={busy || loading || !data?.overridden}
              >
                Reset to environment defaults
              </button>
              <span className={styles.hint}>
                {data?.overridden ? 'Using saved dashboard settings.' : 'Using environment defaults.'}
              </span>
            </div>
          </>
        )}
      </div>
    </section>
  )
}
