import { useCallback, useEffect, useState } from 'react'
import { authApi } from '@/api/auth'
import type { AuthState } from '@/types/auth'

// Polls /api/auth/me once on mount. If auth is disabled (no DASHBOARD_PASSWORD
// set), the failure fallback below still leaves the app usable.
export function useAuth() {
  const [state, setState] = useState<AuthState | null>(null)
  const [checking, setChecking] = useState(true)

  useEffect(() => {
    authApi
      .me()
      .then(setState)
      .catch(() => setState({ auth_required: false, authenticated: true }))
      .finally(() => setChecking(false))
  }, [])

  const login = useCallback(async (password: string) => {
    await authApi.login(password)
    setState({ auth_required: true, authenticated: true })
  }, [])

  const logout = useCallback(async () => {
    await authApi.logout().catch(() => undefined)
    setState({ auth_required: true, authenticated: false })
  }, [])

  return { state, checking, login, logout }
}
