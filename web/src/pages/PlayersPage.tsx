import { Link } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import DataTable, { TablePagination, type TableColumn } from '@/components/DataTable'
import { useTablePage } from '@/hooks/useTablePage'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import { formatDuration, formatRelative } from '@/lib/format'
import type { Player } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

export default function PlayersPage() {
  const { worldId, historical } = useWorldView()
  const { data, loading, error, offset, setOffset, controls } = useTablePage(
    (offset, query, signal) => necrologApi.players(PAGE_SIZE, offset, worldId, query, signal),
    worldId ?? '', historical ? undefined : 15_000,
  )

  const total = data?.total ?? 0
  const name = (p: Player) => survivorName(p.display_name, p.character_name)
  const status = (p: Player) => historical ? 'Historical' : p.online ? 'online' : 'offline'
  const columns: TableColumn<Player>[] = [
    { id: 'survivor', label: 'Survivor', value: name, cell: (p) =>
      <Link to={worldLink(`/players/${encodeURIComponent(p.id)}`, worldId)}>{name(p)}</Link> },
    { id: 'status', label: 'Status', value: status, cell: (p) =>
      <span className={`${styles.badge} ${!historical && p.online ? styles.badgeSuccess : ''}`}>{status(p)}</span> },
    { id: 'playtime', label: 'Playtime', value: (p) => p.total_playtime_ms, className: styles.num,
      cell: (p) => formatDuration(p.total_playtime_ms) },
    { id: 'sessions', label: 'Sessions', value: (p) => p.session_count, className: styles.num },
    { id: 'deaths', label: 'Deaths', value: (p) => p.death_count, className: styles.num },
    { id: 'last-seen', label: 'Last seen', value: (p) => p.last_seen_at, className: styles.muted,
      cell: (p) => formatRelative(p.last_seen_at) },
  ]

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>Survivors</h1>
          <p className={styles.subtitle}>
            {loading ? 'Survivors in this world' : controls.query.filter.trim() ? `${total} matches` : `${total} known`}
          </p>
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      <DataTable label="survivors" rows={data?.items} rowKey={(p) => p.id} columns={columns}
        remote={controls} loading={loading} empty="No survivors recorded for this world." />
      <TablePagination limit={PAGE_SIZE} offset={offset} count={data?.items.length ?? 0}
        total={total} loading={loading} onChange={setOffset} />
    </div>
  )
}
