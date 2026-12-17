export function survivorName(player?: string, character?: string): string {
  const account = player?.trim()
  const life = character?.trim()
  if (!account) return life || 'Unknown survivor'
  return life && life !== account ? `${account} (${life})` : account
}
