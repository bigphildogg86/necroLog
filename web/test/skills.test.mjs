import assert from 'node:assert/strict'
import test from 'node:test'
import { groupRecordedSkills } from '../src/lib/skills.ts'

test('groups recorded levels under Build 42.23 skill names, including zero', () => {
  const groups = groupRecordedSkills([
    { perk: 'Doctor', level: 0 },
    { perk: 'Woodwork', level: 2 },
    { perk: 'Sprinting', level: 0 },
    { perk: 'PlantScavenging', level: 3 },
    { perk: 'Blunt', level: 1 },
    { perk: 'Husbandry', level: 0 },
  ])
  assert.deepEqual(groups.map(({ name, skills }) =>
    [name, skills.map((skill) => [skill.name, skill.level])]), [
    ['Physical', [['Running', 0]]],
    ['Combat - Melee', [['Long Blunt', 1]]],
    ['Crafting', [['Carpentry', 2]]],
    ['Farming', [['Animal Care', 0]]],
    ['Survival', [['First Aid', 0], ['Foraging', 3]]],
  ])
})

test('keeps historical display names and custom perks without filling missing skills', () => {
  assert.deepEqual(groupRecordedSkills([]), [])
  assert.deepEqual(groupRecordedSkills([
    { perk: 'CustomCraft', level: 0 },
    { perk: 'Carpentry', level: 4 },
  ]), [
    { name: 'Crafting', skills: [{ perk: 'Carpentry', level: 4, name: 'Carpentry' }] },
    { name: 'Other skills', skills: [{ perk: 'CustomCraft', level: 0, name: 'CustomCraft' }] },
  ])
})
