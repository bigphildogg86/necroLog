import { SurvivorObservations, InjuryHistory } from '../components/SurvivorTelemetry'
import DataTable from '@/components/DataTable'
import LifeTimeline from '@/components/LifeTimeline'
import { deathCause, deathDate, deathLocation, deathSurvived } from '@/components/DeathTableColumns'
import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import { formatDate, formatDuration, formatSurvival, formatTime } from '@/lib/format'
import { groupRecordedSkills } from '@/lib/skills'
import styles from '@/styles/shared.module.css'
import local from './PlayerDetailPage.module.css'

/** Project Zomboid perks cap at 10. */
const MAX_LEVEL = 10

function SkillBar({ name, level }: { name: string; level: number }) {
  const pct = Math.min(100, (level / MAX_LEVEL) * 100)
  return (
    <div className={local.skill}>
      <span className={local.skillName}>{name}</span>
      <div
        className={local.meter}
        role="meter"
        aria-valuenow={level}
        aria-valuemin={0}
        aria-valuemax={MAX_LEVEL}
        aria-label={`${name} level ${level}`}
      >
        <div className={local.fill} style={{ width: `${pct}%` }} />
      </div>
      <span className={local.skillLevel}>{level}</span>
    </div>
  )
}

export default function PlayerDetailPage() {
  const { worldId, active, historical } = useWorldView()
  const { id = '' } = useParams()
  const selectionKey = JSON.stringify([worldId ?? active?.id, id])
  const [selection, setSelection] = useState({ key: '', life: '', offset: 0 })
  const selectedLife = selection.key === selectionKey ? selection.life : ''
  const timelineOffset = selection.key === selectionKey ? selection.offset : 0
  const { data, loading, error } = useFetch(
    (signal) => necrologApi.player(id, worldId, selectedLife, timelineOffset, signal),
    [id, worldId, selectedLife, timelineOffset], historical ? undefined : 15_000,
  )
  const back = <Link to={worldLink('/players', worldId)} className={styles.subtitle}>← All survivors</Link>

  if (loading && !data) return null
  if (error) return <div className={styles.page}>{back}<div className={styles.error}>{error}</div></div>
  if (!data) return null

  const { player, sessions, deaths, life, zombie_kills: killRecord } = data
  const loadedLife = life ? String(life.death_id ?? 'current') : ''
  if (loadedLife !== selectedLife || player.id !== id ||
      ((worldId ?? active?.id) && player.world_id !== (worldId ?? active?.id))) {
    return <p role="status">Loading survivor stats…</p>
  }
  const skillGroups = groupRecordedSkills(life ? life.skills : data.skills)
  const learning = life ? life.learning : data.learning
  const lifeDeath = deaths.find((death) => death.id === life?.death_id)
  const selectedCharacter = life?.death_id === undefined ? player.character_name : lifeDeath?.character_name

  return (
    <div className={styles.page}>
      <div className={styles.pageHeader}>
        <div>
          <h1 className={styles.pageTitle}>
            {survivorName(player.display_name, selectedCharacter)}{' '}
            {!historical && player.online && (
              <span className={`${styles.badge} ${styles.badgeSuccess}`}>online</span>
            )}
          </h1>
          <p className={styles.subtitle}>
            First seen {formatDate(player.first_seen_at)}
            {player.steam_id && ` · ${player.steam_id}`}
          </p>
        </div>
        {back}
      </div>

      <div className={styles.statGrid}>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{formatDuration(player.total_playtime_ms)}</span>
          <span className={styles.statLabel}>Playtime</span>
        </div>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{player.session_count}</span>
          <span className={styles.statLabel}>Sessions</span>
        </div>
        <div className={styles.statTile}>
          <span className={styles.statValue}>{player.death_count}</span>
          <span className={styles.statLabel}>Deaths</span>
        </div>
      </div>

      <section className={`${styles.card} ${local.cardContent}`} aria-label="Survivor stats scope">
        <label className={local.lifePicker}>
          <span>Stats for</span>
          <select className={styles.select} value={selectedLife} onChange={(event) => setSelection({ key: selectionKey, life: event.target.value, offset: 0 })}>
            <option value="">Account overview</option>
            <option value="current">{survivorName(player.display_name, player.character_name)} · current life</option>
            {deaths.map((death) => <option key={death.id} value={death.id}>
              {survivorName(player.display_name, death.character_name)} · died {formatTime(death.died_at)}
            </option>)}
          </select>
        </label>
        {life?.hours_alive !== undefined && <p>{formatSurvival(life.hours_alive)} survived in-game</p>}
        {life?.zombie_kills !== undefined && <p>{life.zombie_kills.toLocaleString()} zombie kills this life</p>}
        {life?.likely_roadkills !== undefined && <p>{life.likely_roadkills.toLocaleString()} likely roadkills this life</p>}
        {!life && <p className={styles.hint}>Choose a character life to see its timeline.</p>}
      </section>

      {life && <LifeTimeline page={life.timeline?.offset === timelineOffset ? life.timeline : undefined}
        world={player.world_id} death={lifeDeath}
        onPage={(offset) => setSelection({ key: selectionKey, life: selectedLife, offset })} />}

      <section className={local.section} aria-labelledby="survivor-skills">
        <h2 className={styles.pageTitle} id="survivor-skills">{life ? 'Skills recorded in this life' : 'Latest recorded skills'}</h2>
        <div className={styles.card}>
          {skillGroups.length === 0 ? (
            <div className={styles.empty}>
              {life ? 'No skill snapshot recorded for this life.' : 'No skills recorded. Levels are logged when a player logs in.'}
            </div>
          ) : (
            <div className={styles.stack}>
              {skillGroups.map((group) => <section className={local.skillGroup} key={group.name}>
                <h3 className={styles.sectionTitle}>{group.name}</h3>
                <div className={local.skills}>
                  {group.skills.map((skill) => <SkillBar key={skill.perk} name={skill.name} level={skill.level} />)}
                </div>
              </section>)}
            </div>
          )}
        </div>
      </section>

      <SurvivorObservations records={life?.telemetry} />
      <InjuryHistory records={life?.injuries} />

      {killRecord && <section className={local.section} aria-labelledby="survivor-kills">
        <h2 id="survivor-kills" className={styles.pageTitle}>Zombie kills</h2>
        <div className={`${styles.card} ${local.cardContent}`}>
          <p>{killRecord.zombie_kills.toLocaleString()} account lifetime in this world</p>
          {data.likely_roadkills !== undefined && <p>{data.likely_roadkills.toLocaleString()} likely roadkills recorded for this account in this world</p>}
          <p>{killRecord.best_life_kills.toLocaleString()} best single life</p>
          {killRecord.current_kills !== undefined && <p>{killRecord.current_kills.toLocaleString()} current character</p>}
        </div>
      </section>}

      {learning && <section className={local.section} aria-labelledby="learning-and-media">
        <h2 id="learning-and-media" className={styles.pageTitle}>Learning &amp; Media</h2>
        <div className={`${styles.card} ${local.cardContent}`}>
          {learning.activity.pages_read !== undefined &&
            <p>{learning.activity.pages_read.toLocaleString()} pages read · {learning.activity.books_finished ?? 0} books finished</p>}
          {learning.activity.tv_exposure_game_seconds !== undefined && <p title="Estimated elapsed game time within the same room as a playing VHS">
            About {(learning.activity.tv_exposure_game_seconds / 60).toLocaleString(undefined, { maximumFractionDigits: 1 })} in-game minutes near a playing TV
          </p>}
          {learning.books && learning.books.length > 0 && <ul className={styles.insetList}>
            {learning.books.map((book) => <li key={book.type}>
              {book.title} · Last recorded progress {book.page.toLocaleString()} / {book.length.toLocaleString()} pages
            </li>)}
          </ul>}
        </div>
      </section>}

      {life && !learning && <p className={styles.muted}>No reading or VHS activity was recorded for this life.</p>}

      <section className={local.section} aria-labelledby="survivor-deaths">
        <h2 className={styles.pageTitle} id="survivor-deaths">Deaths</h2>
        <DataTable label="survivor deaths" rows={deaths} rowKey={(d) => d.id} empty="No deaths recorded." columns={[
          { ...deathDate, search: (d) => [formatTime(d.died_at), survivorName(player.display_name, d.character_name),
            d.obituary_title, d.obituary].join(' '),
            cell: (d) => <div className={local.deathDetails}>
              <div><strong>{survivorName(player.display_name, d.character_name)}</strong></div>
              {formatTime(d.died_at)}
              {d.obituary_title && <p className={styles.proseTitle}>{d.obituary_title}</p>}
              {d.obituary && <p className={styles.prose}>{d.obituary}</p>}
            </div> },
          deathCause, deathSurvived,
          { id: 'kills', label: 'Zombie kills', value: (d) => d.zombie_kills, className: styles.num,
            cell: (d) => d.zombie_kills?.toLocaleString() ?? '—' },
          deathLocation,
        ]} />
      </section>

      <section className={local.section} aria-labelledby="survivor-sessions">
        <h2 className={styles.pageTitle} id="survivor-sessions">Sessions</h2>
        <DataTable label="sessions" rows={sessions} rowKey={(s) => `${s.started_at}:${s.ended_at}`}
          empty="No sessions recorded." columns={[
            { id: 'started', label: 'Started', value: (s) => s.started_at, className: styles.muted,
              cell: (s) => formatTime(s.started_at), search: (s) => formatTime(s.started_at) },
            { id: 'ended', label: 'Ended', value: (s) => s.ended_at, className: styles.muted,
              cell: (s) => s.ended_at ? formatTime(s.ended_at) : 'in progress',
              search: (s) => s.ended_at ? formatTime(s.ended_at) : 'in progress' },
            { id: 'duration', label: 'Duration', value: (s) => s.duration_ms, className: styles.num,
              cell: (s) => formatDuration(s.duration_ms), search: (s) => formatDuration(s.duration_ms) },
            { id: 'reason', label: 'End', value: (s) => s.end_reason || undefined, className: styles.muted },
          ]} />
      </section>
    </div>
  )
}
