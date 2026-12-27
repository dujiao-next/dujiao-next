import type { FooterContact } from '../composables/useFooterConfig'

function validURL(url: string, protocols: string[]) {
  try {
    const parsed = new URL(url)
    return protocols.includes(parsed.protocol) && !parsed.username && !parsed.password
  } catch {
    return false
  }
}

export function customContactLinks(links: unknown) {
  if (!Array.isArray(links)) return []
  return links.flatMap((item: unknown) => {
    if (!item || typeof item !== 'object') return []
    const link = item as Record<string, unknown>
    const name = typeof link.name === 'string' ? link.name.trim() : ''
    const url = typeof link.url === 'string' ? link.url.trim() : ''
    if (!name || !validURL(url, ['http:', 'https:'])) return []
    return [{ name, url }]
  })
}

export function supportLinks(contact?: FooterContact & { custom_links?: unknown }) {
  const links = customContactLinks(contact?.custom_links)
    .map(link => ({ ...link, kind: 'custom' as const }))
  const standard = (['telegram', 'whatsapp', 'email', 'support_url'] as const).flatMap(kind => {
    const value = contact?.[kind]
    if (typeof value !== 'string' || !value.trim()) return []
    const url = kind === 'email' ? 'mailto:' + value.trim() : value.trim()
    const protocols = kind === 'support_url' ? ['https:', 'tg:', 'mailto:']
      : kind === 'telegram' ? ['https:', 'tg:'] : kind === 'email' ? ['mailto:'] : ['https:']
    return validURL(url, protocols) ? [{ kind, name: '', url }] : []
  })
  return [...links, ...standard]
}
