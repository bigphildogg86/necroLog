import { useCallback, useEffect, useState } from 'react'
import { authApi } from '@/api/auth'
import { ApiError } from '@/api/client'
import type { AuthState } from '@/types/auth'

export function useAuth() {
  const [state, setState] = useState<AuthState | null>(null)
  const [checking, setChecking] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    authApi
      .me()
      .then(setState)
      .catch(() => setError('Could not check dashboard access. Reload to try again.'))
      .finally(() => setChecking(false))
  }, [])

  const login = useCallback(async (password: string) => {
    await authApi.login(password)
    const session = await authApi.me()
    if (!session.authenticated) throw new Error('Sign-in could not be confirmed. Check that your browser accepts the session cookie.')
    setState(session)
  }, [])

  const logout = useCallback(async () => {
    setError('')
    try {
      await authApi.logout()
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setError('Could not sign out. Please try again.')
        return
      }
    }
    setState((current) => current && { ...current, authenticated: false })
  }, [])

  return { state, checking, error, login, logout }
}
