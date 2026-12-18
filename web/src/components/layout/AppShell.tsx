import type { ReactNode } from 'react'
import { useLocation, useMatch } from 'react-router-dom'
import { useWorldView } from '@/hooks/useWorldView'
import Navbar from './Navbar'
import styles from './AppShell.module.css'

interface Props {
  children: ReactNode
  onLogout?: () => void
}

export default function AppShell({ children, onLogout }: Props) {
  const { worldId, active, historical, unknown } = useWorldView()
  const { pathname } = useLocation()
  const systemPage = useMatch('/system') !== null

  return (
    <div className={styles.shell}>
      <Navbar onLogout={onLogout} />
      <main className={styles.main}>
        {unknown ? (
          <p role="status" className={styles.worldNotice}>World “{worldId}” is unavailable. Choose a world from the picker.</p>
        ) : historical && (
          <p role="status" className={styles.worldNotice}>
            {systemPage ? 'System controls the live server.' : 'Historical view.'}
            {active && ` Live ingest: ${active.name}.`}
          </p>
        )}
        {/* Remount world-scoped pages so pending requests and pagination
            from the previous world cannot carry over. */}
        <div key={systemPage ? '/system' : `${pathname}:${worldId ?? active?.id ?? ''}`}>{children}</div>
      </main>
    </div>
  )
}
