import test from 'node:test'
import assert from 'node:assert/strict'
import { isOrderPollable, isOrderStatusPollable } from '../src/utils/status.ts'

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

test('split order keeps polling while any child order can still change', () => {
  // 任一子单退款后父单会被置为 partially_refunded，但其余子单仍在履约中
  assert.equal(isOrderPollable({
    status: 'partially_refunded',
    children: [{ status: 'refunded' }, { status: 'paid' }],
  }), true)
  assert.equal(isOrderPollable({
    status: 'partially_refunded',
    children: [{ status: 'refunded' }, { status: 'fulfilling' }],
  }), true)
  assert.equal(isOrderPollable({
    status: 'partially_refunded',
    children: [{ status: 'refunded' }, { status: 'partially_delivered' }],
  }), true)
})

test('split order stops polling once every child order is terminal', () => {
  assert.equal(isOrderPollable({
    status: 'partially_refunded',
    children: [{ status: 'refunded' }, { status: 'delivered' }],
  }), false)
  assert.equal(isOrderPollable({
    status: 'refunded',
    children: [{ status: 'refunded' }, { status: 'refunded' }],
  }), false)
  assert.equal(isOrderPollable({
    status: 'canceled',
    children: [{ status: 'canceled' }, { status: 'canceled' }],
  }), false)
})

test('order without children falls back to the top-level status', () => {
  assert.equal(isOrderPollable({ status: 'pending_payment' }), true)
  assert.equal(isOrderPollable({ status: 'partially_refunded' }), false)
  assert.equal(isOrderPollable({ status: 'completed', children: [] }), false)
  assert.equal(isOrderPollable({ status: 'paid', children: [null, { status: '' }] }), true)
  assert.equal(isOrderPollable({ status: 'delivered', children: [null, {}] }), false)
  assert.equal(isOrderPollable(null), false)
  assert.equal(isOrderPollable(undefined), false)
})
