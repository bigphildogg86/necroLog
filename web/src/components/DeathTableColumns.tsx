import type { TableColumn } from './DataTable'
import { formatSurvival, formatTime } from '@/lib/format'
import type { Death } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'

const cause = (death: Death) => death.is_pvp ? 'PvP' : 'Zombie'
const location = ({ x, y }: Death) =>
  x !== undefined && y !== undefined ? `${Math.round(x)}, ${Math.round(y)}` : undefined

export const deathCause: TableColumn<Death> = {
  id: 'cause', label: 'Cause', value: cause,
  cell: (d) => <span className={`${styles.badge} ${d.is_pvp ? styles.badgeError : ''}`}>{cause(d)}</span>,
}
export const deathSurvived: TableColumn<Death> = {
  id: 'survived', label: 'Survived', value: (d) => d.hours_alive, className: styles.num,
  cell: (d) => formatSurvival(d.hours_alive), search: (d) => formatSurvival(d.hours_alive),
}
export const deathLocation: TableColumn<Death> = {
  id: 'location', label: 'Location', value: location, className: styles.muted,
}
export const deathDate: TableColumn<Death> = {
  id: 'died', label: 'Died', value: (d) => d.died_at, className: styles.muted,
  cell: (d) => formatTime(d.died_at), search: (d) => formatTime(d.died_at),
}
