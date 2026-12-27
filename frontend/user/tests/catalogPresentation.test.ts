import test from 'node:test'
import assert from 'node:assert/strict'
import { catalogPrice, productHeading, visibleGroups } from '../src/utils/catalogPresentation.ts'

test('only format CNY amounts in Chinese storefronts', () => {
  assert.equal(catalogPrice('125.00 CNY', 'zh-CN'), '¥125.00')
  assert.equal(catalogPrice('0.00 CNY', 'zh-TW'), '¥0.00')
  assert.equal(catalogPrice('125.00 CNY', 'en-US'), '125.00 CNY')
  assert.equal(catalogPrice('12.30 USD', 'zh-CN'), '12.30 USD')
  assert.equal(catalogPrice('满 30.00 CNY 减 5.00 CNY', 'zh-CN'), '满 ¥30.00 减 ¥5.00')
  assert.equal(catalogPrice('-', 'zh-CN'), '-')
})

test('move explicit attributes into badges without changing product terms', () => {
  assert.deepEqual(productHeading('ChatGPT Go 兑换码｜自动发码', ['自动发码', '美区']), {
    title: 'ChatGPT Go 兑换码', tags: ['自动发码', '美区'],
  })
  assert.deepEqual(productHeading('ChatGPT Pro100新老(到期)开通 质保一个月｜渠道四（美区）'), {
    title: 'ChatGPT Pro100新老(到期)开通', tags: ['质保一个月', '渠道四（美区）'],
  })
  assert.deepEqual(productHeading('🔥 超级低价--GPT Plus 一个月成品账号【质保全程订阅和封号】'), {
    title: 'GPT Plus 一个月成品账号', tags: ['质保全程订阅和封号'],
  })
  assert.deepEqual(productHeading('普通版（不含质保）'), { title: '普通版（不含质保）', tags: [] })
  assert.equal(productHeading('【仅限续费】').title, '【仅限续费】')
})

test('prefer an explicit automatic code delivery label only on automatic products', () => {
  assert.deepEqual(productHeading('ChatGPT Go 兑换码｜自动发码', [], 'auto'), {
    title: 'ChatGPT Go 兑换码', tags: [], delivery: '自动发码',
  })
  assert.equal(productHeading('限定款｜自动发码', [], 'manual').delivery, undefined)
})

test('keep populated children and their parent, hide only known empty categories', () => {
  const groups = [{ id: 1, children: [{ id: 2 }, { id: 3 }] }, { id: 4, children: [] }]
  assert.deepEqual(visibleGroups(groups, new Set([1, 2, 4])), [{ id: 1, children: [{ id: 3 }] }])
  assert.deepEqual(visibleGroups(groups, new Set()), groups)
  assert.deepEqual(visibleGroups(groups, new Set([2, 3])), [{ id: 1, children: [] }, groups[1]])
})
