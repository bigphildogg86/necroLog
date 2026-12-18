import { useState } from 'react'
import { necrologApi } from '@/api/necrolog'
import MapLocationLink from '@/components/MapLocationLink'
import { formatMapLocation } from '@/lib/mapLocation'
import DataTable, { TablePagination, type TableColumn } from '@/components/DataTable'
import { useTablePage } from '@/hooks/useTablePage'
import { useWorldView } from '@/hooks/useWorldView'
import { formatPageRange, formatTime } from '@/lib/format'
import { survivorName } from '@/lib/survivorName'
import type { ActivityRow } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

const KINDS = [
  { value: '', label: 'All' },
  { value: 'player.connected', label: 'Connects' },
  { value: 'player.disconnected', label: 'Disconnects' },
  { value: 'player.died', label: 'Deaths' },
  { value: 'skill.snapshot', label: 'Skills' },
  { value: 'character.created', label: 'New characters' },
  { value: 'player.book_pages', label: 'Reading' },
]

const eventLabels: Record<string, string> = {
  'player.connected': 'Connected',
  'player.disconnected': 'Disconnected',
  'player.died': 'Death',
  'skill.snapshot': 'Skill snapshot',
  'character.created': 'Character created',
  'player.book_pages': 'Reading',
}

const columns: TableColumn<ActivityRow>[] = [
  { id: 'when', label: 'When', value: (e) => e.ts, className: styles.muted,
    cell: (e) => e.reading && e.reading.end > e.ts ? `${formatTime(e.ts)} – ${formatTime(e.reading.end)}` : formatTime(e.ts) },
  { id: 'kind', label: 'Kind', value: (e) => eventLabels[e.kind] ?? e.kind.replace(/[._]/g, ' '),
    cell: (e) => e.reading ? `Read ${formatPageRange(e.reading.first, e.reading.last)} of ${e.reading.title}`
      : eventLabels[e.kind] ?? e.kind.replace(/[._]/g, ' ') },
  { id: 'survivor', label: 'Survivor', value: (e) => e.actor ? survivorName(e.actor, e.character_name) : undefined },
  { id: 'location', label: 'Location', value: formatMapLocation, className: styles.muted,
    cell: (e) => <MapLocationLink point={e} kind={e.kind === 'player.died' ? 'death' : 'location'} /> },
  { id: 'source', label: 'Source', value: (e) => e.source, className: styles.muted },
]

export default function ActivityPage() {
  const { worldId, active, historical } = useWorldView()
  const activityWorld = worldId ?? active?.id
  const [kind, setKind] = useState('')
  const { data, loading, error, offset, setOffset, controls } = useTablePage(
    (offset, query, signal) => necrologApi.activity(PAGE_SIZE, offset, kind || undefined, activityWorld, query, signal),
    JSON.stringify([activityWorld, kind]), historical ? undefined : 30_000,
  )

  const total = data?.total ?? 0

  return (
    <div className={`${styles.page} ${styles.compact}`}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>Activity</h1>
          <p className={styles.subtitle}>Recorded events for the selected world</p>
        </div>
        <div className={styles.actions} aria-label="Event filters" role="group">
          {KINDS.map((k) => (
            <button
              key={k.value}
              className={`${styles.button} ${kind === k.value ? '' : styles.buttonGhost}`}
              aria-pressed={kind === k.value}
              onClick={() => { setKind(k.value); setOffset(0) }}
            >
              {k.label}
            </button>
          ))}
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}

      <DataTable label="activity" rows={data?.items} rowKey={(e) => e.id} columns={columns}
        remote={controls} loading={loading} empty="No events yet." />
      <TablePagination limit={PAGE_SIZE} offset={offset} count={data?.items.length ?? 0}
        total={total} loading={loading} onChange={setOffset} />
    </div>
  )
}
