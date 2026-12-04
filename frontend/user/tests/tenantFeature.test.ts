import test from 'node:test'
import assert from 'node:assert/strict'
import { filterVisiblePersonalSections, isAffiliateAvailableOnSite } from '../src/utils/tenantFeature.ts'

const sections = [
  { key: 'overview' },
  { key: 'orders' },
  { key: 'affiliate' },
  { key: 'reseller' },
  { key: 'wallet' },
]

test('main site exposes affiliate entry and reseller console for reseller owners', () => {
  const visible = filterVisiblePersonalSections(sections, {
    isResellerTenant: false,
    canAccessResellerConsole: true,
  })
  assert.deepEqual(visible.map((item) => item.key), ['overview', 'orders', 'affiliate', 'reseller', 'wallet'])
})

test('reseller subsite hides affiliate entry', () => {
  const visible = filterVisiblePersonalSections(sections, {
    isResellerTenant: true,
    canAccessResellerConsole: false,
  })
  assert.deepEqual(visible.map((item) => item.key), ['overview', 'orders', 'wallet'])
})

test('non-reseller users never see the reseller console entry', () => {
  const visible = filterVisiblePersonalSections(sections, {
    isResellerTenant: false,
    canAccessResellerConsole: false,
  })
  assert.equal(visible.some((item) => item.key === 'reseller'), false)
  assert.equal(visible.some((item) => item.key === 'affiliate'), true)
})

test('affiliate availability is the inverse of reseller tenant', () => {
  assert.equal(isAffiliateAvailableOnSite(false), true)
  assert.equal(isAffiliateAvailableOnSite(true), false)
})
