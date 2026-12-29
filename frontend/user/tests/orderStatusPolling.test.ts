import test from 'node:test'
import assert from 'node:assert/strict'
import { isOrderStatusPollable } from '../src/utils/status.ts'

test('order detail keeps polling while the order can still change', () => {
  assert.equal(isOrderStatusPollable('pending_payment'), true)
  assert.equal(isOrderStatusPollable('paid'), true)
  assert.equal(isOrderStatusPollable('fulfilling'), true)
  assert.equal(isOrderStatusPollable('partially_delivered'), true)
  assert.equal(isOrderStatusPollable('PAID'), true)
})

test('order detail stops polling once the order reaches a terminal status', () => {
  assert.equal(isOrderStatusPollable('delivered'), false)
  assert.equal(isOrderStatusPollable('completed'), false)
  assert.equal(isOrderStatusPollable('canceled'), false)
  assert.equal(isOrderStatusPollable('expired'), false)
  assert.equal(isOrderStatusPollable('refunded'), false)
  assert.equal(isOrderStatusPollable('partially_refunded'), false)
})

test('order detail does not poll without a status', () => {
  assert.equal(isOrderStatusPollable(undefined), false)
  assert.equal(isOrderStatusPollable(''), false)
})
