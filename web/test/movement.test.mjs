import assert from 'node:assert/strict'
import test from 'node:test'
import { colorSurvivors, coordinateGridStep, fitCoordinates, liveMovementPoints, loadSurvivorMovements,
  observationsThrough, visibleMapTiles } from '../src/lib/movement.ts'

test('fit preserves tile scale and the direction of X and Y', () => {
  const points = [{ x: 7600, y: 3000 }, { x: 7850, y: 3050 }]
  const view = fitCoordinates(points, 700, 400, 1, { x: 0, y: 0 })
  const first = view.project(points[0])
  const second = view.project(points[1])
  assert.ok(second.x > first.x && second.y > first.y)
  assert.ok(first.x >= 0 && first.y >= 0 && second.x <= 700 && second.y <= 400)
  assert.ok(Math.abs((second.x - first.x) / (second.y - first.y) - 5) < 1e-9)
  assert.deepEqual(view.unproject(first), points[0])
})

test('a single point can be centered, panned and zoomed', () => {
  const point = { x: 7600, y: 3000 }
  let view = fitCoordinates([point], 420, 320, 1, { x: 0, y: 0 })
  const scale = view.scale
  assert.deepEqual(view.project(point), { x: 210, y: 160 })
  view = fitCoordinates([point], 420, 320, 2, { x: -10, y: 20 })
  assert.equal(view.scale, scale * 2)
  assert.deepEqual(view.project(point), { x: 200, y: 180 })
  assert.ok(coordinateGridStep(view.scale) > 0)
})

test('survivors receive distinct colors regardless of selection order', () => {
  const survivors = [...'dacfegb'].map((id) => ({ id, name: id.toUpperCase() }))
  const colors = colorSurvivors(survivors)
  assert.equal(new Set(colors.map(({ color }) => color)).size, survivors.length)
  assert.deepEqual(colorSurvivors([...survivors].reverse()), colors)
})

test('movement loads more than four survivors and preserves successful paths when one fails', async () => {
  const survivors = colorSurvivors([...'abcdefg'].map((id) => ({ id, name: id.toUpperCase() })))
  const { movements, failed } = await loadSurvivorMovements(survivors, async (id) => {
    if (id === 'b') throw new Error('Timed out')
    return { id }
  }, new AbortController().signal)
  assert.equal(failed, 1)
  assert.deepEqual(movements.map(({ survivor, data }) => [survivor.id, data.id]),
    [...'acdefg'].map((id) => [id, id]))
})

test('replay clips each trail independently and includes observations exactly at the playhead', () => {
  const tracks = [[{ at: 10 }, { at: 20 }, { at: 30 }], [{ at: 90 }, { at: 100 }]]
  const replay = (until) => tracks.map((track) => observationsThrough(track, until)).filter((track) => track.length)
  assert.deepEqual(replay(9), [])
  assert.deepEqual(replay(20), [[{ at: 10 }, { at: 20 }]])
  assert.deepEqual(replay(95), [[{ at: 10 }, { at: 20 }, { at: 30 }], [{ at: 90 }]])
})

test('each online survivor gets one ring at their latest recent position in their trail color', () => {
  const [ann, bry, cal, dee] = colorSurvivors(['ann', 'bry', 'cal', 'dee'].map((id) => ({ id, name: id })))
  const point = (survivor, at) => ({ survivor, at, x: 10, y: 20 })
  const annLatest = point(ann, 200_000)
  const bryLatest = point(bry, 180_000)
  const trails = [
    { tracks: [[annLatest], [point(ann, 170_000)]], logs: [] },
    { tracks: [[bryLatest]], logs: [point(bry, 201_000)] },
    { tracks: [[point(cal, 201_000)]], logs: [] },
    { tracks: [[point(dee, 50_000)]], logs: [] },
  ]
  assert.deepEqual(liveMovementPoints(trails, new Set(['ann', 'bry', 'dee']), 210_000), [annLatest, bryLatest])
})

test('game pyramid tiles use the game origin and visible bounds', () => {
  const map = { tile_size: 256, max_level: 4, bounds: { left: 0, top: 0, right: 19968, bottom: 16128 } }
  const frame = fitCoordinates([{ x: 7900, y: 11500 }, { x: 8100, y: 11600 }], 488, 288, 1, { x: 0, y: 0 })
  const tiles = visibleMapTiles(map, frame, 488, 288)
  assert.ok(tiles.some(({ level, x, y, left, top }) => level === 0 && x === 31 && y === 45 && left === 7936 && top === 11520))
  assert.ok(tiles.every(({ level, span }) => level === 0 && span === 256))
  const outside = fitCoordinates([{ x: -1500, y: -1800 }], 488, 288, 1, { x: 0, y: 0 })
  assert.deepEqual(visibleMapTiles(map, outside, 488, 288), [])
})
