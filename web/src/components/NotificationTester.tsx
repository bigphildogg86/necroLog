import { useEffect, useState } from 'react'
import { necrologApi } from '@/api/necrolog'
import { testApi } from '@/api/obituary'
import { useFetch } from '@/hooks/useFetch'
import { survivorName } from '@/lib/survivorName'
import type { TestObituaryResult, TestTarget } from '@/types/obituary'
import styles from '@/styles/shared.module.css'

/**
 * The notification harness: pick a player, pretend they just died, and see
 * exactly what would be posted.
 *
 * Nothing here writes to the database. A test event enqueued through the
 * outbox would claim that death's dedupe key and silently swallow the real
 * alert later, so the server renders and posts directly instead.
 */
export default function NotificationTester({ personaVersion }: { personaVersion?: number }) {
  const { data: config, error: configError, reload: reloadConfig } =
    useFetch(() => testApi.config(), [personaVersion])
  const { data: players } = useFetch(() => necrologApi.players(200, 0), [])

  const [playerId, setPlayerId] = useState('')
  const [personaId, setPersonaId] = useState<number | ''>('')
  const [provider, setProvider] = useState('')
  const [isPvP, setIsPvP] = useState(false)
  const [hoursAlive, setHoursAlive] = useState('')
  const [target, setTarget] = useState<TestTarget>('test')
  const [confirmProd, setConfirmProd] = useState(false)

  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<string | null>(null)
  const [result, setResult] = useState<TestObituaryResult | null>(null)
  const [pingNote, setPingNote] = useState<string | null>(null)

  useEffect(() => {
    if (!playerId && players?.items.length) setPlayerId(players.items[0].id)
  }, [players, playerId])

  useEffect(() => {
    if (!provider && config) setProvider(config.configured_provider)
  }, [config, provider])

  // Switching away from the live channel drops the confirmation, so it can
  // never carry over to a later send you did not mean to make.
  useEffect(() => {
    if (target !== 'prod') setConfirmProd(false)
  }, [target])

  const targetAvailable = config?.targets?.[target] ?? false
  const canSend = targetAvailable && (target !== 'prod' || confirmProd)

  async function run(send: boolean) {
    setBusy(true)
    setFailure(null)
    setPingNote(null)
    if (send) setResult(null)
    try {
      const res = await testApi.obituary({
        player_id: playerId,
        persona_id: personaId === '' ? undefined : personaId,
        provider: provider || undefined,
        is_pvp: isPvP,
        hours_alive: hoursAlive === '' ? undefined : Number(hoursAlive),
        send,
        target,
        confirm: confirmProd,
      })
      setResult(res)
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'request failed')
    } finally {
      setBusy(false)
    }
  }

  async function ping() {
    setBusy(true)
    setFailure(null)
    setPingNote(null)
    try {
      const res = await testApi.ping(target, confirmProd)
      setPingNote(
        res.sent
          ? `Webhook reachable — a test message was posted to the ${target} channel.`
          : `Webhook failed: ${res.send_error ?? 'unknown error'}`,
      )
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'request failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className={styles.card}>
      <div className={styles.stack}>
        <div>
          <h2 className={styles.sectionTitle}>Test a death announcement</h2>
          <p className={styles.subtitle}>
            Writes up a real player as if they had just died. Nothing is recorded — no
            death, no obituary, and nothing in the outbox.
          </p>
        </div>

        {configError && <div className={styles.error}>{configError}</div>}
        {failure && <div className={styles.error}>{failure}</div>}
        {pingNote && <div className={styles.success}>{pingNote}</div>}

        {config && !config.generation_enabled && (
          <div className={styles.warning}>
            Obituary generation is disabled — no API key is set for{' '}
            <strong>{config.configured_provider}</strong>. Deaths are announced with the
            plain embed. You can still preview that fallback below.
          </div>
        )}

        <div className={styles.formGrid}>
          <div className={styles.field}>
            <label className={styles.label} htmlFor="test-player">Player</label>
            <select
              id="test-player"
              className={styles.select}
              value={playerId}
              onChange={(e) => setPlayerId(e.target.value)}
              disabled={busy}
            >
              {players?.items.map((p) => (
                <option key={p.id} value={p.id}>
                  {survivorName(p.display_name, p.character_name)}
                </option>
              ))}
            </select>
            <span className={styles.hint}>Their real playtime, skills, and deaths are used.</span>
          </div>

          <div className={styles.field}>
            <label className={styles.label} htmlFor="test-persona">Persona</label>
            <select
              id="test-persona"
              className={styles.select}
              value={personaId === '' ? '' : String(personaId)}
              onChange={(e) => setPersonaId(e.target.value === '' ? '' : Number(e.target.value))}
              disabled={busy}
            >
              <option value="">Active persona</option>
              {config?.personas.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>

          <div className={styles.field}>
            <label className={styles.label} htmlFor="test-provider">Model provider</label>
            <select
              id="test-provider"
              className={styles.select}
              value={provider}
              onChange={(e) => setProvider(e.target.value)}
              disabled={busy}
            >
              {config?.providers.map((p) => (
                <option key={p} value={p}>
                  {p}
                  {p === config.configured_provider ? ' — configured' : ''}
                </option>
              ))}
            </select>
            <span className={styles.hint}>
              Overrides the configured provider for this one run, so both voices can be
              compared without a redeploy.
            </span>
          </div>

          <div className={styles.field}>
            <label className={styles.label} htmlFor="test-hours">Hours survived</label>
            <input
              id="test-hours"
              className={styles.input}
              type="number"
              min="0"
              value={hoursAlive}
              onChange={(e) => setHoursAlive(e.target.value)}
              placeholder="unknown"
              disabled={busy}
            />
            <span className={styles.hint}>
              Leave blank to test the path where only user.txt logged the death.
            </span>
          </div>

          <div className={styles.field}>
            <span className={styles.label}>Death type</span>
            <label className={styles.checkboxRow}>
              <input
                type="checkbox"
                checked={isPvP}
                onChange={(e) => setIsPvP(e.target.checked)}
                disabled={busy}
              />
              Killed by another player
            </label>
          </div>

          <div className={styles.field}>
            <label className={styles.label} htmlFor="test-target">Channel</label>
            <select
              id="test-target"
              className={styles.select}
              value={target}
              onChange={(e) => setTarget(e.target.value as TestTarget)}
              disabled={busy}
            >
              <option value="test">
                Dev channel{config && !config.targets.test ? ' — not configured' : ''}
              </option>
              <option value="prod">
                Live channel{config && !config.targets.prod ? ' — not configured' : ''}
              </option>
            </select>
            {target === 'test' && config && !config.targets.test && (
              <span className={styles.hint}>Set DISCORD_TEST_WEBHOOK_URL to enable sending.</span>
            )}
          </div>
        </div>

        {target === 'prod' && (
          <div className={styles.warning}>
            <strong>Live channel.</strong> This posts a fake death where everyone will read
            it.
            <label className={styles.checkboxRow} style={{ marginTop: 8 }}>
              <input
                type="checkbox"
                checked={confirmProd}
                onChange={(e) => setConfirmProd(e.target.checked)}
                disabled={busy}
              />
              I mean to post this to the live channel
            </label>
          </div>
        )}

        <div className={styles.actions}>
          <button className={styles.button} onClick={() => run(false)} disabled={busy || !playerId}>
            Preview
          </button>
          <button
            className={`${styles.button} ${target === 'prod' ? styles.buttonDanger : ''}`}
            onClick={() => run(true)}
            disabled={busy || !playerId || !canSend}
          >
            {target === 'prod' ? 'Send to live channel' : 'Send to dev channel'}
          </button>
          <button
            className={`${styles.button} ${styles.buttonGhost}`}
            onClick={ping}
            disabled={busy || !canSend}
          >
            Ping webhook only
          </button>
          <button
            className={`${styles.button} ${styles.buttonGhost}`}
            onClick={reloadConfig}
            disabled={busy}
          >
            Refresh
          </button>
        </div>

        <p className={styles.hint}>
          Preview generates the obituary and shows it without posting — the cheap way to
          iterate on a prompt.
        </p>

        {result && <TestResult result={result} />}
      </div>
    </section>
  )
}

function TestResult({ result }: { result: TestObituaryResult }) {
  return (
    <div className={styles.stack}>
      <div className={styles.actions}>
        {result.sent ? (
          <span className={`${styles.badge} ${styles.badgeSuccess}`}>
            Posted to {result.target} channel
          </span>
        ) : result.send_error ? (
          <span className={`${styles.badge} ${styles.badgeError}`}>Send failed</span>
        ) : (
          <span className={`${styles.badge} ${styles.badgeInfo}`}>Preview — not posted</span>
        )}
        {result.fallback && (
          <span className={`${styles.badge} ${styles.badgeError}`}>Plain embed fallback</span>
        )}
        {result.provider && (
          <span className={styles.badge}>
            {result.provider} · {result.model}
          </span>
        )}
        <span className={styles.muted}>{result.latency_ms} ms</span>
      </div>

      {result.send_error && <div className={styles.error}>{result.send_error}</div>}

      {result.generation_error && (
        <div className={styles.warning}>
          Generation failed, so this is what the channel would actually receive:{' '}
          {result.generation_error}
        </div>
      )}

      {result.body && (
        <div>
          <span className={styles.label}>Obituary</span>
          {result.title && <p className={styles.proseTitle}>{result.title}</p>}
          <p className={styles.prose}>{result.body}</p>
        </div>
      )}

      <details>
        <summary className={styles.label} style={{ cursor: 'pointer' }}>
          Prompt sent to the model
        </summary>
        <pre className={styles.pre}>{result.prompt}</pre>
      </details>

      {result.payload !== undefined && (
        <details>
          <summary className={styles.label} style={{ cursor: 'pointer' }}>
            Discord payload
          </summary>
          <pre className={styles.pre}>{JSON.stringify(result.payload, null, 2)}</pre>
        </details>
      )}
    </div>
  )
}
