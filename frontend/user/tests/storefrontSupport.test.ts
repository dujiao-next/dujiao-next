import assert from 'node:assert/strict'
import test from 'node:test'
import { customContactLinks, supportLinks } from '../src/utils/storefrontSupport.ts'

test('custom contacts keep valid named web links and reject credentials or other schemes', () => {
  const valid = { name: 'QQ', url: 'https://example.com/qq' }
  assert.deepEqual(customContactLinks([
    null, {}, { name: ' QQ ', url: ' https://example.com/qq ' },
    { name: ' ', url: valid.url }, { name: 'x', url: 'https://user@example.com/' },
    { name: 'x', url: 'javascript:void(0)' }, { name: 'x', url: 'tg://resolve' },
  ]), [valid])
  assert.deepEqual(customContactLinks(null), [])
})

test('support uses configured contacts only and works with custom links alone', () => {
  assert.deepEqual(supportLinks(undefined), [])
  const custom_links = [{ name: 'QQ', url: 'https://example.com/qq' }]
  assert.equal(supportLinks({ custom_links })[0]?.name, 'QQ')
  const rows = supportLinks({
    custom_links, telegram: 'tg://resolve?domain=test', whatsapp: 'https://wa.me/123',
    email: 'help@example.com', support_url: 'javascript:void(0)',
  })
  assert.deepEqual(rows.map(row => row.url), [
    'https://example.com/qq', 'tg://resolve?domain=test', 'https://wa.me/123', 'mailto:help@example.com',
  ])
})
