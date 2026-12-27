import type { CategoryGroup } from './category'

// 只换展示符号，金额精度仍由 useLocalized.formatPrice 处理。
export const catalogPrice = (formatted: string, locale: string) =>
  locale.startsWith('zh') ? formatted.replace(/(\d+\.\d{2}) CNY\b/g, '¥$1') : formatted

export function productHeading(original: string, tags: string[] | null = [], fulfillment?: string) {
  // 仅拆分明确的标题后缀，不从价格、品名或质保期限推测套餐权益。
  let title = original.trim().replace(/^🔥\s*(?:超级低价\s*--\s*)?/, '')
  const attributes: string[] = []
  const suffix = /(?:[｜|]\s*([^|｜]{1,20})|【([^【】]{1,20})】|\s+(质保[一二三六十\d]+个?[月年天]))$/u
  for (let i = 0; i < 2; i++) {
    const match = suffix.exec(title)
    if (!match || !title.slice(0, match.index).trim()) break
    attributes.unshift((match[1] || match[2] || match[3] || '').trim())
    title = title.slice(0, match.index).trim()
  }
  const labels = new Set([...attributes, ...(tags ?? [])].filter(Boolean))
  const delivery = fulfillment === 'auto' ? [...labels].find(tag => /^(自动发码|自動發碼)$/.test(tag)) : undefined
  if (delivery) labels.delete(delivery)
  return { title: title || original, tags: [...labels], ...(delivery && { delivery }) }
}

export function visibleGroups(groups: CategoryGroup[], empty: ReadonlySet<number>) {
  return groups
    .map(group => ({ ...group, children: group.children.filter(child => !empty.has(child.id)) }))
    .filter(group => !empty.has(group.id) || group.children.length > 0)
}
