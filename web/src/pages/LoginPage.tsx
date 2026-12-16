import { useState, type FormEvent } from 'react'
import styles from './LoginPage.module.css'

interface Props {
  onLogin: (password: string) => Promise<void>
  adminOnly?: boolean
}

export default function LoginPage({ onLogin, adminOnly }: Props) {
  const [password, setPassword] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await onLogin(password)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'login failed')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className={styles.wrap}>
      <form className={styles.card} onSubmit={submit}>
        <h1 className={styles.title}>{adminOnly ? 'System sign-in' : 'necroLog'}</h1>
        <p className={styles.subtitle}>{adminOnly ? 'Enter the dashboard password to open System.' : 'Enter the dashboard password to continue.'}</p>
        <input
          className={styles.input}
          type="password"
          aria-label="Dashboard password"
          autoComplete="current-password"
          placeholder="Password"
          value={password}
          onChange={e => setPassword(e.target.value)}
          autoFocus
        />
        {error && <p className={styles.error}>{error}</p>}
        <button className={styles.button} type="submit" disabled={busy || password === ''}>
          {busy ? 'Signing in…' : 'Sign in'}
        </button>
      </form>
    </div>
  )
}
