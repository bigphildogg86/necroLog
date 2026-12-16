import assert from 'node:assert/strict'
import test from 'node:test'
import { coordinateGridStep, fitCoordinates, mapBounds, visibleMapImage, visibleMapTiles } from '../src/lib/movement.ts'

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

test('map image calibration uses the same coordinates as the trail', () => {
  const bounds = mapBounds(['7600', '3000', '7800', '3100'])
  const view = fitCoordinates([{ x: 7600, y: 3000 }, { x: 7800, y: 3100 }], 488, 288, 1, { x: 0, y: 0 })
  assert.deepEqual(visibleMapImage(bounds, view, 488, 288, 800, 400), {
    sx: 0, sy: 0, sw: 800, sh: 400, dx: 44, dy: 44, dw: 400, dh: 200,
  })
  assert.deepEqual(view.project({ x: 7700, y: 3050 }), { x: 244, y: 144 })

  const zoomed = fitCoordinates([{ x: 7600, y: 3000 }, { x: 7800, y: 3100 }], 488, 288, 2, { x: 0, y: 0 })
  const crop = visibleMapImage(bounds, zoomed, 488, 288, 800, 400)
  assert.deepEqual(crop, { sx: 156, sy: 56, sw: 488, sh: 288, dx: 0, dy: 0, dw: 488, dh: 288 })
  assert.equal(visibleMapImage({ left: 0, top: 0, right: 500, bottom: 500 }, view, 488, 288, 800, 400), null)
})

test('map bounds reject empty values, inverted corners and non-finite input', () => {
  assert.equal(mapBounds(['', '3000', '7800', '3100']), null)
  assert.equal(mapBounds(['7800', '3000', '7600', '3100']), null)
  assert.equal(mapBounds(['Infinity', '3000', '7800', '3100']), null)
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
