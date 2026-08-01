import { Link, NavLink } from 'react-router-dom'
import styles from './Navbar.module.css'

interface Props {
  onLogout?: () => void
}

export default function Navbar({ onLogout }: Props) {
  return (
    <header className={styles.header}>
      <nav className={styles.nav}>
        <Link to="/" className={styles.brand}>
          __PROJECT_NAME__
        </Link>
        <div className={styles.links}>
          <NavLink
            to="/"
            end
            className={({ isActive }) => isActive ? `${styles.link} ${styles.active}` : styles.link}
          >
            Items
          </NavLink>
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
