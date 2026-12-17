import assert from 'node:assert/strict'
import test from 'node:test'
import { resolveCheckoutChannel } from '../src/utils/checkoutChannel.ts'

const options = {
  channels: [{ id: 1 }, { id: 2 }],
  online: true,
  defaultId: 2,
  manual: false,
  current: null,
  disabled: (_channel: { id: number }) => false,
}

test('preselects only the configured channel after options load, preserving order', () => {
  assert.equal(resolveCheckoutChannel({ ...options, channels: [] }), null)
  assert.equal(resolveCheckoutChannel(options), 2)
  assert.deepEqual(options.channels.map(c => c.id), [1, 2])
  assert.equal(resolveCheckoutChannel({ ...options, defaultId: undefined }), null)
  assert.equal(resolveCheckoutChannel({ ...options, defaultId: 0, channels: [{ id: 1 }] }), null)
})

test('does not substitute another channel for an unavailable or out-of-range default', () => {
  assert.equal(resolveCheckoutChannel({ ...options, channels: [{ id: 1 }] }), null)
  assert.equal(resolveCheckoutChannel({ ...options, disabled: c => c.id === 2 }), null)
  assert.equal(resolveCheckoutChannel({ ...options, current: 2, online: false }), null)
})

test('keeps manual choices through refreshes and requires reselection after invalidation', () => {
  const manual = { ...options, current: 1, manual: true }
  assert.equal(resolveCheckoutChannel(manual), 1)
  assert.equal(resolveCheckoutChannel({ ...manual, disabled: c => c.id === 1 }), null)
  assert.equal(resolveCheckoutChannel({ ...manual, channels: [{ id: 2 }] }), null)
  assert.equal(resolveCheckoutChannel({ ...manual, current: null }), null)
})
