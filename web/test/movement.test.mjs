import assert from 'node:assert/strict'
import test from 'node:test'
import { coordinateGridStep, fitCoordinates } from '../src/lib/movement.ts'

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
