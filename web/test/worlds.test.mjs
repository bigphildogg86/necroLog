import assert from 'node:assert/strict'
import test from 'node:test'
import { resolveWorldView, worldLink, worldSearch } from '../src/lib/worlds.ts'

const active = { id: 'FirstLive', name: 'FirstLive', active: true }
const archive = { id: 'servertest', name: 'servertest', active: false }

test('world view defaults to live and never treats a historical world as active', () => {
  assert.deepEqual(resolveWorldView([active, archive]), {
    active, historical: false, unknown: false,
  })
  assert.deepEqual(resolveWorldView([active, archive], archive.id), {
    active, historical: true, unknown: false,
  })
  assert.deepEqual(resolveWorldView([active, archive], 'missing'), {
    active, historical: true, unknown: true,
  })
  const loading = resolveWorldView(null, archive.id)
  assert.equal(loading.historical, true)
  assert.equal(loading.unknown, false)
})

test('world navigation preserves query parameters and uses the default URL for live', () => {
  const filters = new URLSearchParams('kind=player.died&offset=50&world=old')
  assert.equal(worldSearch(archive.id, filters), 'kind=player.died&offset=50&world=servertest')
  assert.equal(worldSearch(undefined, filters), 'kind=player.died&offset=50')
  assert.equal(filters.get('world'), 'old')
  assert.equal(worldLink('/players/bob', archive.id), '/players/bob?world=servertest')
  assert.equal(worldLink('/players/bob'), '/players/bob')
  assert.equal(worldLink('/activity', 'one&kind=bad'), '/activity?world=one%26kind%3Dbad')
})
