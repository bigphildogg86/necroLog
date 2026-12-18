import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { testApi } from '@/api/obituary'
import DataTable, { TablePagination, type TableColumn } from '@/components/DataTable'
import { deathCause, deathDate, deathLocation, deathSurvived } from '@/components/DeathTableColumns'
import { useTablePage } from '@/hooks/useTablePage'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import type { Death } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'

const PAGE_SIZE = 50

export default function ObituariesPage({ canAdmin }: { canAdmin: boolean }) {
  const { worldId, active, historical } = useWorldView()
  const deathWorld = worldId ?? active?.id
  const [search] = useSearchParams()
  const death = search.get('death') || undefined
  const { data, loading, error, reload, offset, setOffset, controls } = useTablePage(
    (offset, query, signal) => necrologApi.deaths(PAGE_SIZE, offset, deathWorld, death, query, signal),
    JSON.stringify([deathWorld, death]), historical ? undefined : 30_000,
  )
  const [note, setNote] = useState<string | null>(null)
  const [failure, setFailure] = useState<string | null>(null)

  const total = data?.total ?? 0
  const name = (d: Death) => survivorName(d.display_name, d.character_name)

  async function regenerate(deathId: number) {
    setNote(null)
    setFailure(null)
    try {
      await testApi.regenerate(deathId)
      setNote('Queued — the obituary job will rewrite this death on its next run.')
      reload()
    } catch (e) {
      setFailure(e instanceof Error ? e.message : 'request failed')
    }
  }

  const columns: TableColumn<Death>[] = [
    { id: 'survivor', label: 'Survivor', value: name,
      search: (d) => [name(d), d.obituary_title, d.obituary, d.zombie_kills].join(' '),
      cell: (d) => <>
        {d.player_id ? <Link to={worldLink(`/players/${encodeURIComponent(d.player_id)}`, worldId)}>{name(d)}</Link> : name(d)}
        {d.obituary_title && <p className={styles.proseTitle}>{d.obituary_title}</p>}
        {d.obituary && <p className={styles.prose}>{d.obituary}</p>}
        {d.zombie_kills !== undefined && <p className={styles.muted}>
          Zombies killed · {d.zombie_kills.toLocaleString()}
        </p>}
      </> },
    deathCause, deathSurvived, deathLocation, deathDate,
  ]
  if (canAdmin && !historical) columns.push({
    id: 'actions', label: 'Actions', cell: (d) => <button type="button"
      className={`${styles.button} ${styles.buttonGhost}`} onClick={() => regenerate(d.id)}
      title={d.obituary ? 'Write this obituary again' : 'Queue an obituary'}>
      {d.obituary ? 'Regenerate' : 'Write'}
    </button>,
  })

  return (
    <div className={`${styles.page} ${styles.reading}`}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>{death ? 'Obituary' : 'Obituaries'}</h1>
          {death ? <Link to={worldLink('/obituaries', worldId)}>All obituaries</Link> :
            <p className={styles.subtitle}>{loading ? 'Recorded deaths' : controls.query.filter.trim()
              ? `${total} matches` : `${total} deaths recorded`}</p>}
        </div>
      </div>

      {error && <div className={styles.error}>{error}</div>}
      {failure && <div className={styles.error}>{failure}</div>}
      {note && <div className={styles.success}>{note}</div>}

      <DataTable label="obituaries" key={death ?? 'list'} rows={error ? [] : data?.items} rowKey={(d) => d.id}
        columns={columns} remote={death ? undefined : controls} loading={loading} empty="No deaths recorded yet." />
      {!death && <TablePagination limit={PAGE_SIZE} offset={offset} count={data?.items.length ?? 0}
        total={total} loading={loading} onChange={setOffset} />}
    </div>
  )
}
