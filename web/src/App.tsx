import { Routes, Route } from 'react-router-dom'
import AppShell from '@/components/layout/AppShell'
import DashboardPage from '@/pages/DashboardPage'
import PlayersPage from '@/pages/PlayersPage'
import PlayerDetailPage from '@/pages/PlayerDetailPage'
import ObituariesPage from '@/pages/ObituariesPage'
import ActivityPage from '@/pages/ActivityPage'
import MovementPage from '@/pages/MovementPage'
import SessionRecapPage from '@/pages/SessionRecapPage'
import AdminPage from '@/pages/AdminPage'
import LoginPage from '@/pages/LoginPage'
import { useAuth } from '@/hooks/useAuth'
import { WorldViewProvider } from '@/hooks/useWorldView'

export default function App() {
  const { state, checking, login, logout } = useAuth()

  if (checking) return null
  if (state?.auth_required && !state.authenticated) {
    return <LoginPage onLogin={login} />
  }

  return (
    <WorldViewProvider>
      <AppShell onLogout={state?.auth_required ? logout : undefined}>
        <Routes>
          <Route path="/" element={<DashboardPage />} />
          <Route path="/players" element={<PlayersPage />} />
          <Route path="/players/:id" element={<PlayerDetailPage />} />
          <Route path="/obituaries" element={<ObituariesPage />} />
          <Route path="/activity" element={<ActivityPage />} />
          <Route path="/movement" element={<MovementPage />} />
          <Route path="/reports/session-recap" element={<SessionRecapPage />} />
          <Route path="/system" element={<AdminPage />} />
        </Routes>
      </AppShell>
    </WorldViewProvider>
  )
}
