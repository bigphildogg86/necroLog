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
import styles from '@/styles/shared.module.css'

export default function App() {
  const { state, checking, error, login, logout } = useAuth()

  if (checking) return null
  if (!state) return <p role="alert" className={styles.error}>{error}</p>
  if (state.auth_required && !state.authenticated && !state.guest_view) {
    return <LoginPage onLogin={login} />
  }
  const canAdmin = state.authenticated

  return (
    <WorldViewProvider key={canAdmin ? 'admin' : 'guest'}>
      <AppShell onLogout={state.auth_required && canAdmin ? logout : undefined}>
        {error && <p role="alert" className={styles.error}>{error}</p>}
        <Routes>
          <Route path="/" element={<DashboardPage />} />
          <Route path="/players" element={<PlayersPage />} />
          <Route path="/players/:id" element={<PlayerDetailPage />} />
          <Route path="/obituaries" element={<ObituariesPage canAdmin={canAdmin} />} />
          <Route path="/activity" element={<ActivityPage />} />
          <Route path="/movement" element={<MovementPage />} />
          <Route path="/reports/session-recap" element={<SessionRecapPage canAdmin={canAdmin} />} />
          <Route path="/system" element={canAdmin ? <AdminPage /> : <LoginPage onLogin={login} adminOnly />} />
        </Routes>
      </AppShell>
    </WorldViewProvider>
  )
}
