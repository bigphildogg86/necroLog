import assert from 'node:assert/strict'
import test from 'node:test'
import { formatMapLocation, mapLocationLink, readMapLocation } from '../src/lib/mapLocation.ts'

test('map location links preserve exact coordinates in the selected world', () => {
  const worldId = 'archive & other'
  const url = new URL(mapLocationLink(worldId, { x: 0, y: -39.7 }, 'death'), 'https://example.com')
  assert.equal(url.pathname, '/movement')
  assert.equal(url.searchParams.get('world'), worldId)
  assert.deepEqual(readMapLocation(url.searchParams, worldId),
    { worldId, x: 0, y: -39.7, kind: 'death' })
  assert.equal(readMapLocation(url.searchParams, 'FirstLive'), undefined)
  assert.equal(formatMapLocation({ x: 0, y: -39.7 }), '0, -40')
  assert.equal(formatMapLocation({ x: 10 }), undefined)
})

test('map locations reject absent coordinates and keep older encounter links working', () => {
  const query = (text) => readMapLocation(new URLSearchParams(text), 'FirstLive')
  assert.equal(query('pin_world=FirstLive&x=&y=4'), undefined)
  assert.equal(query('pin_world=FirstLive&x=2&y=1000001'), undefined)
  assert.deepEqual(query('encounter_world=FirstLive&x=1&y=2'),
    { worldId: 'FirstLive', x: 1, y: 2, kind: 'encounter' })
})
