import { Link } from 'react-router-dom'
import { formatPageRange, formatTime } from '@/lib/format'
import { worldSearch } from '@/lib/worlds'
import type { Death, LifeTimelineEntry, LifeTimelinePage } from '@/types/necrolog'
import MapLocationLink from './MapLocationLink'
import shared from '@/styles/shared.module.css'
import styles from './LifeTimeline.module.css'

const count = (n: number, unit: string) => `${n.toLocaleString()} ${unit}${n === 1 ? '' : 's'}`

function eventSummary(entry: LifeTimelineEntry) {
  switch (entry.kind) {
    case 'skill':
      return { label: entry.perk, details: entry.previous_level == null
        ? `Level ${entry.level} recorded` : `Level ${entry.previous_level} → ${entry.level}` }
    case 'kills':
      return { label: 'Zombie kills', details: entry.previous_total == null
        ? `${count(entry.total, 'kill')} ${entry.end === undefined ? 'at the first tally' : 'by the last tally'}`
        : `+${count(entry.total - entry.previous_total, 'kill')} · ${entry.total.toLocaleString()} total` }
    case 'reading':
      return { label: entry.title, details: `${entry.pages === entry.length ? 'Finished · ' : ''}Read ${formatPageRange(entry.previous_pages + 1, entry.pages)}` }
    case 'encounter':
      return { label: 'Zombie encounter', details: count(entry.hits, 'recorded hit') }
  }
}

function TimelineTime({ at }: { at: number }) {
  return <time className={shared.hint} dateTime={new Date(at).toISOString()}>{formatTime(at)}</time>
}

export default function LifeTimeline({ page, death, world, onPage }: {
  page?: LifeTimelinePage
  death?: Death
  world: string
  onPage: (offset: number) => void
}) {
  const ending = page?.offset === 0 ? death : undefined
  return <section className={`${shared.card} ${shared.stack}`} aria-labelledby="life-timeline-title">
    <h2 className={shared.sectionTitle} id="life-timeline-title">Life timeline</h2>
    {!page && <p role="status" className={shared.muted}>Loading timeline…</p>}
    {page && !page.items.length && !ending && <p className={shared.muted}>No timeline events were recorded for this life.</p>}
    {page && (page.items.length > 0 || ending) && <ol className={styles.timeline}>
      {page.items.map((entry, index) => {
        const { label, details } = eventSummary(entry)
        return <li key={`${entry.at}:${entry.kind}:${index}`}>
          <div><TimelineTime at={entry.at} />{entry.kind !== 'encounter' && entry.end !== undefined && entry.end > entry.at &&
            <> – <TimelineTime at={entry.end} /></>}</div>
          <div><strong>{label}</strong> · {details}</div>
          {entry.kind === 'encounter' && entry.end > entry.at && <span className={shared.hint}>
            Last hit <TimelineTime at={entry.end} />
          </span>}
          <MapLocationLink point={entry} world={world} kind={entry.kind === 'encounter' ? 'encounter' : 'location'}
            label="View on map" description={`View ${label} at ${formatTime(entry.kind === 'encounter' ? entry.at : entry.end ?? entry.at)} on map`} />
        </li>
      })}
      {ending && <li>
        <TimelineTime at={ending.died_at} />
        <strong>{ending.obituary_title || (ending.obituary ? 'Obituary' : 'Death')}</strong>
        {ending.zombie_kills !== undefined && <span>{count(ending.zombie_kills, 'zombie kill')} at death</span>}
        {ending.obituary && <p className={shared.prose}>{ending.obituary}</p>}
        {!ending.obituary && <span className={shared.hint}>No obituary recorded.</span>}
        <div className={shared.actions}>
          <MapLocationLink point={ending} world={world} kind="death" label="View on map" description="View death location on map" />
          {ending.obituary && <Link to={`/obituaries?${worldSearch(world, { death: String(ending.id) })}`}>Open obituary</Link>}
        </div>
      </li>}
    </ol>}
    {page?.partial_encounters && <p className={shared.hint}>Encounter coverage is partial for this life.</p>}
    {page && (page.has_older || page.offset > 0) && <div className={shared.actions} aria-label="Timeline pages">
      <button type="button" className={`${shared.button} ${shared.buttonGhost}`} disabled={!page.has_older}
        onClick={() => onPage(page.offset + page.limit)}>Older events</button>
      <button type="button" className={`${shared.button} ${shared.buttonGhost}`} disabled={page.offset === 0}
        onClick={() => onPage(Math.max(0, page.offset - page.limit))}>Newer events</button>
    </div>}
  </section>
}
