import { SurvivorObservations, InjuryHistory } from '../components/SurvivorTelemetry'
import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { necrologApi } from '@/api/necrolog'
import { useFetch } from '@/hooks/useFetch'
import { useWorldView } from '@/hooks/useWorldView'
import { worldLink } from '@/lib/worlds'
import { survivorName } from '@/lib/survivorName'
import { formatDate, formatDuration, formatSurvival, formatTime } from '@/lib/format'
import type { Skill } from '@/types/necrolog'
import styles from '@/styles/shared.module.css'
import local from './PlayerDetailPage.module.css'

/** Project Zomboid perks cap at 10. */
const MAX_LEVEL = 10

function SkillBar({ skill }: { skill: Skill }) {
  const pct = Math.min(100, (skill.level / MAX_LEVEL) * 100)
  return (
    <div className={local.skill}>
      <span className={local.skillName}>{skill.perk}</span>
      <div
        className={local.meter}
        role="meter"
        aria-valuenow={skill.level}
        aria-valuemin={0}
        aria-valuemax={MAX_LEVEL}
        aria-label={`${skill.perk} level ${skill.level}`}
      >
        <div className={local.fill} style={{ width: `${pct}%` }} />
      </div>
      <span className={local.skillLevel}>{skill.level}</span>
    </div>
  )
}

export default function PlayerDetailPage() {
  const { worldId, active, historical } = useWorldView()
  const { id = '' } = useParams()
  const selectionKey = JSON.stringify([worldId ?? active?.id, id])
  const [selection, setSelection] = useState({ key: '', life: '' })
  const selectedLife = selection.key === selectionKey ? selection.life : ''
  const { data, loading, error } = useFetch(
    () => necrologApi.player(id, worldId, selectedLife), [id, worldId, selectedLife], historical ? undefined : 15_000,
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
  const skills = life ? life.skills : data.skills
  const learning = life ? life.learning : data.learning
  const selectedCharacter = life?.death_id === undefined
    ? player.character_name : deaths.find((death) => death.id === life.death_id)?.character_name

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

      <section className={styles.card} aria-label="Survivor stats scope">
        <label>
          Stats for{' '}
          <select value={selectedLife} onChange={(event) => setSelection({ key: selectionKey, life: event.target.value })}>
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
      </section>

      <div>
        <h2 className={styles.pageTitle}>{life ? 'Skills recorded in this life' : 'Latest recorded skills'}</h2>
        <div className={styles.card}>
          {skills.length === 0 ? (
            <div className={styles.empty}>
              {life ? 'No skill snapshot recorded for this life.' : 'No skills recorded. Levels are logged when a player logs in.'}
            </div>
          ) : (
            <div className={local.skills}>
              {skills.map((s) => <SkillBar key={s.perk} skill={s} />)}
            </div>
          )}
        </div>
      </div>

      <SurvivorObservations records={life?.telemetry} />
      <InjuryHistory records={life?.injuries} />

      {killRecord && <section aria-labelledby="survivor-kills">
        <h2 id="survivor-kills" className={styles.pageTitle}>Zombie kills</h2>
        <div className={styles.card}>
          <p>{killRecord.zombie_kills.toLocaleString()} account lifetime in this world</p>
          {data.likely_roadkills !== undefined && <p>{data.likely_roadkills.toLocaleString()} likely roadkills recorded for this account in this world</p>}
          <p>{killRecord.best_life_kills.toLocaleString()} best single life</p>
          {killRecord.current_kills !== undefined && <p>{killRecord.current_kills.toLocaleString()} current character</p>}
        </div>
      </section>}

      {learning && <section aria-labelledby="learning-and-media">
        <h2 id="learning-and-media" className={styles.pageTitle}>Learning &amp; Media</h2>
        <div className={styles.card}>
          {learning.activity.pages_read !== undefined &&
            <p>{learning.activity.pages_read.toLocaleString()} pages read · {learning.activity.books_finished ?? 0} books finished</p>}
          {learning.activity.tv_exposure_game_seconds !== undefined && <p title="Estimated elapsed game time within the same room as a playing VHS">
            About {(learning.activity.tv_exposure_game_seconds / 60).toLocaleString(undefined, { maximumFractionDigits: 1 })} in-game minutes near a playing TV
          </p>}
          {learning.books && <ul>
            {learning.books.map((book) => <li key={book.type}>
              {book.title} · Last recorded progress {book.page.toLocaleString()} / {book.length.toLocaleString()} pages
            </li>)}
          </ul>}
        </div>
      </section>}

      {life && !learning && <p className={styles.muted}>No reading or VHS activity was recorded for this life.</p>}

      <div>
        <h2 className={styles.pageTitle}>Deaths</h2>
        <div className={styles.tableWrap}>
          {deaths.length === 0 ? (
            <div className={styles.empty}>Still alive.</div>
          ) : (
            <table className={styles.table}>
              <thead>
                <tr>
                  <th>Died</th>
                  <th>Cause</th>
                  <th>Survived</th>
                  <th>Zombie kills</th>
                  <th>Location</th>
                </tr>
              </thead>
              <tbody>
                {deaths.map((d) => (
                  <tr key={d.id}>
                    <td className={styles.muted}>
                      <div><strong>{survivorName(player.display_name, d.character_name)}</strong></div>
                      {formatTime(d.died_at)}
                      {/* Prose belongs under the row, not squeezed into a
                          column of its own. */}
                      {d.obituary_title && (
                        <p className={styles.proseTitle}>{d.obituary_title}</p>
                      )}
                      {d.obituary && <p className={styles.prose}>{d.obituary}</p>}
                    </td>
                    <td>
                      {d.is_pvp ? (
                        <span className={`${styles.badge} ${styles.badgeError}`}>PvP</span>
                      ) : (
                        <span className={styles.badge}>Zombie</span>
                      )}
                    </td>
                    <td className={styles.num}>{formatSurvival(d.hours_alive)}</td>
                    <td className={styles.num}>{d.zombie_kills?.toLocaleString() ?? "—"}</td>
                    <td className={styles.muted}>
                      {d.x !== undefined ? `${Math.round(d.x)}, ${Math.round(d.y!)}` : '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>

      <div>
        <h2 className={styles.pageTitle}>Sessions</h2>
        <div className={styles.tableWrap}>
          {sessions.length === 0 ? (
            <div className={styles.empty}>No sessions recorded.</div>
          ) : (
            <table className={styles.table}>
              <thead>
                <tr>
                  <th>Started</th>
                  <th>Ended</th>
                  <th>Duration</th>
                  <th>End</th>
                </tr>
              </thead>
              <tbody>
                {sessions.map((s, i) => (
                  <tr key={i}>
                    <td className={styles.muted}>{formatTime(s.started_at)}</td>
                    <td className={styles.muted}>
                      {s.ended_at ? formatTime(s.ended_at) : 'in progress'}
                    </td>
                    <td className={styles.num}>{formatDuration(s.duration_ms)}</td>
                    <td className={styles.muted}>{s.end_reason || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </div>
  )
}
