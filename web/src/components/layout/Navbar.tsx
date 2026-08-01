import { Link, NavLink } from 'react-router-dom'
import styles from './Navbar.module.css'

interface Props {
  onLogout?: () => void
}

const LINKS = [
  { to: '/', label: 'Dashboard', end: true },
  { to: '/players', label: 'Survivors', end: false },
  { to: '/obituaries', label: 'Obituaries', end: false },
  { to: '/activity', label: 'Activity', end: false },
  { to: '/system', label: 'System', end: false },
]

export default function Navbar({ onLogout }: Props) {
  return (
    <header className={styles.header}>
      <nav className={styles.nav}>
        <Link to="/" className={styles.brand}>
          necroLog
        </Link>
        <div className={styles.links}>
          {LINKS.map((link) => (
            <NavLink
              key={link.to}
              to={link.to}
              end={link.end}
              className={({ isActive }) =>
                isActive ? `${styles.link} ${styles.active}` : styles.link
              }
            >
              {link.label}
            </NavLink>
          ))}
        </div>
        {onLogout && (
          <button className={styles.logout} onClick={onLogout}>
            Log out
          </button>
        )}
      </nav>
    </header>
  )
}
