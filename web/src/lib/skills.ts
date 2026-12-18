import type { Skill } from '../types/necrolog'

// English names and parent categories from the Project Zomboid 42.23 perk registry.
const perkCategories = [
  ['Physical', [
    ['Fitness', 'Fitness'],
    ['Lightfoot', 'Lightfooted'],
    ['Nimble', 'Nimble'],
    ['Sprinting', 'Running'],
    ['Sneak', 'Sneaking'],
    ['Strength', 'Strength'],
  ]],
  ['Combat - Firearms', [
    ['Aiming', 'Aiming'],
    ['Reloading', 'Reloading'],
  ]],
  ['Combat - Melee', [
    ['Axe', 'Axe'],
    ['LongBlade', 'Long Blade'],
    ['Blunt', 'Long Blunt'],
    ['Maintenance', 'Maintenance'],
    ['SmallBlade', 'Short Blade'],
    ['SmallBlunt', 'Short Blunt'],
    ['Spear', 'Spear'],
  ]],
  ['Crafting', [
    ['Blacksmith', 'Blacksmithing'],
    ['Woodwork', 'Carpentry'],
    ['Carving', 'Carving'],
    ['Cooking', 'Cooking'],
    ['Electricity', 'Electrical'],
    ['Glassmaking', 'Glassmaking'],
    ['FlintKnapping', 'Knapping'],
    ['Masonry', 'Masonry'],
    ['Mechanics', 'Mechanics'],
    ['Pottery', 'Pottery'],
    ['Tailoring', 'Tailoring'],
    ['MetalWelding', 'Welding'],
  ]],
  ['Farming', [
    ['Farming', 'Agriculture'],
    ['Husbandry', 'Animal Care'],
    ['Butchering', 'Butchering'],
  ]],
  ['Survival', [
    ['Doctor', 'First Aid'],
    ['Fishing', 'Fishing'],
    ['PlantScavenging', 'Foraging'],
    ['Tracking', 'Tracking'],
    ['Trapping', 'Trapping'],
  ]],
] as const

interface DisplaySkill extends Skill {
  name: string
}

export function groupRecordedSkills(skills: Skill[]): { name: string; skills: DisplaySkill[] }[] {
  const remaining = new Map(skills.map((skill) => [skill.perk, skill]))
  const categories = perkCategories.map<{ name: string; skills: DisplaySkill[] }>(([name, perks]) => ({
    name,
    skills: perks.flatMap(([id, name]) => {
      const skill = remaining.get(id) ?? remaining.get(name)
      remaining.delete(id)
      remaining.delete(name)
      return skill ? [{ ...skill, name }] : []
    }),
  })).filter((category) => category.skills.length > 0)
  if (remaining.size) {
    categories.push({ name: 'Other skills', skills: [...remaining.values()]
      .map((skill) => ({ ...skill, name: skill.perk }))
      .sort((a, b) => a.name.localeCompare(b.name)) })
  }
  return categories
}
