import { Routes, Route } from 'react-router-dom'
import AppShell from '@/components/layout/AppShell'
import AdminPage from '@/pages/AdminPage'
import LoginPage from '@/pages/LoginPage'
import { useAuth } from '@/hooks/useAuth'

export default function App() {
  const { state, checking, login, logout } = useAuth()

  if (checking) return null
  if (state?.auth_required && !state.authenticated) {
    return <LoginPage onLogin={login} />
  }

  return (
    <AppShell onLogout={state?.auth_required ? logout : undefined}>
      <Routes>
        <Route path="/" element={<AdminPage />} />
      </Routes>
    </AppShell>
  )
}
