import { Link, NavLink } from 'react-router-dom'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import styles from './Navbar.module.css'

interface Props {
  onLogout?: () => void
}

const LINKS = [
  { to: '/', label: 'Dashboard', end: true },
  { to: '/players', label: 'Survivors', end: false },
  { to: '/obituaries', label: 'Obituaries', end: false },
  { to: '/activity', label: 'Activity', end: false },
  { to: '/movement', label: 'Movement', end: false },
  { to: '/reports/session-recap', label: 'Session recap', end: false },
  { to: '/system', label: 'System', end: false },
]

export default function Navbar({ onLogout }: Props) {
  const { worldId, active, worlds, loading, error, selectWorld, movementMap, recapPreview } = useWorldView()
  const selected = worldId ?? active?.id ?? ''
  const showPlaceholder = !worlds.some((world) => world.id === selected)

  return (
    <header className={styles.header}>
      <nav className={styles.nav}>
        <Link to={worldLink('/', worldId)} className={styles.brand}>
          necroLog
        </Link>
        <div className={styles.links}>
          {LINKS.filter((link) => (link.to !== '/movement' || movementMap) &&
            (link.to !== '/reports/session-recap' || recapPreview)).map((link) => (
            <NavLink
              key={link.to}
              to={worldLink(link.to, worldId)}
              end={link.end}
              className={({ isActive }) =>
                isActive ? `${styles.link} ${styles.active}` : styles.link
              }
            >
              {link.label}
            </NavLink>
          ))}
        </div>
        <div className={styles.controls}>
          <label className={styles.worldPicker}>
            <span>World</span>
            <select value={selected} onChange={(event) => selectWorld(event.target.value)} disabled={!worlds.length}>
              {showPlaceholder && (
                <option value={selected}>
                  {worldId ?? (loading ? 'Loading…' : 'Active world')}
                </option>
              )}
              {worlds.map((world) => (
                <option key={world.id} value={world.id}>
                  {world.name}{world.active ? ' (active)' : ''}
                </option>
              ))}
            </select>
          </label>
          {error && <span className={styles.worldError} role="status">World list unavailable</span>}
          {onLogout && (
            <button className={styles.logout} onClick={onLogout}>
              Log out
            </button>
          )}
        </div>
      </nav>
    </header>
  )
}
