import type { InjuryObservation, SurvivorObservation } from '../types/necrolog'
import styles from '@/styles/shared.module.css'

const modes = { on_foot: 'On foot', driver: 'Driving', passenger: 'Passenger' } as const

function observationText(record: SurvivorObservation) {
  switch (record.kind) {
    case 'survivor.travel_mode': return record.mode ? modes[record.mode] : null
    case 'survivor.xp_gain': return record.perk && record.xp ? record.perk + ' +' + record.xp.toLocaleString() + ' XP' : null
    case 'survivor.recipe_learned': return record.label ? 'Learned ' + record.label : null
    case 'survivor.occupation': return record.label ? 'Occupation · ' + record.label : null
    case 'survivor.media_training': return record.xp ? 'Media training · ' + record.xp.toLocaleString() + ' XP' : 'Media training · Recipe learned'
    default: return null
  }
}

export function SurvivorObservations({ records }: { records?: SurvivorObservation[] }) {
  if (!records?.length) return null
  return <section className={styles.stack}>
    <h3>Survivor observations</h3>
    <ul className={styles.insetList}>{records.map((record, index) => {
      const text = observationText(record)
      return text && <li key={record.observed_at + ':' + index}>
        <strong>{record.player}</strong> · {text} · {new Date(record.observed_at).toLocaleString()}
      </li>
    })}</ul>
  </section>
}

export function InjuryHistory({ records }: { records?: InjuryObservation[] }) {
  if (!records?.length) return null
  return <section className={styles.stack}>
    <h3>Private injury observations</h3>
    <p>Counts show affected body parts at each sample.</p>
    <ul className={styles.insetList}>{records.map((record, index) => <li key={record.observed_at + ':' + index}>
      <strong>{record.player}</strong> · {record.bites} bitten · {record.scratches} scratched · {record.bleeding} bleeding
      {' · '}{new Date(record.observed_at).toLocaleString()}
    </li>)}</ul>
  </section>
}
