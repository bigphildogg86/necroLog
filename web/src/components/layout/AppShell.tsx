import type { ReactNode } from 'react'
import Navbar from './Navbar'
import styles from './AppShell.module.css'

interface Props {
  children: ReactNode
  onLogout?: () => void
}

export default function AppShell({ children, onLogout }: Props) {
  return (
    <div className={styles.shell}>
      <Navbar onLogout={onLogout} />
      <main className={styles.main}>{children}</main>
    </div>
  )
}
