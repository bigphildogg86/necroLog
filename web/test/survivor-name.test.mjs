import assert from 'node:assert/strict'
import test from 'node:test'
import { survivorName } from '../src/lib/survivorName.ts'

test('formats the account first and uses only recorded names', () => {
  assert.equal(survivorName('bigphildogg86', 'Mara Vale'), 'bigphildogg86 (Mara Vale)')
  assert.equal(survivorName('bigphildogg86'), 'bigphildogg86')
  assert.equal(survivorName(' Bry ', ' Bry '), 'Bry')
  assert.equal(survivorName(undefined, undefined), 'Unknown survivor')
})
