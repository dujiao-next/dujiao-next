// The caller supplies the same filtered channels and amount check as the checkout UI.
export function resolveCheckoutChannel<T extends { id: number }>(options: {
  channels: readonly T[]
  current: number | null
  manual: boolean
  defaultId?: number
  online: boolean
  disabled: (channel: T) => boolean
}): number | null {
  const { channels, current, manual, defaultId, online, disabled } = options
  if (!online) return null
  const id = manual ? current : defaultId
  if (!id) return null
  const channel = channels.find(item => Number(item.id) === id)
  return channel && !disabled(channel) ? id : null
}
