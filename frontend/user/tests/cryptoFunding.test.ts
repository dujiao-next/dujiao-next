import test from 'node:test'
import assert from 'node:assert/strict'
import { resolveCryptoFunding } from '../src/utils/cryptoFunding.ts'

const now = Date.parse('2026-10-12T12:00:00Z')
const order = { order_no: 'ORDER-1', status: 'pending_payment', expires_at: '2026-10-12T12:20:00Z' }
const address = '0x' + '1'.repeat(40)
const base = {
  payment_id: 7, provider_type: 'dujiaopay', interaction_mode: 'qr', order_paid: false,
  chain: 'base', token_id: 'base-usdc', channel_type: 'base-usdc', chain_amount: '23.000001',
  wallet_address: address, qr_code: address, expires_at: '2026-10-12T12:10:00Z',
}
const tronAddress = 'T' + 'A'.repeat(33)
const tron = {
  ...base, chain: 'tron', channel_type: 'tron-usdt', token_id: 'tron-usdt',
  wallet_address: tronAddress, qr_code: tronAddress,
}

test('offer only fixed markets for exact DujiaoPay QR pairs', () => {
  const market = resolveCryptoFunding(order, base, now)
  assert.equal(market?.swap, 'https://www.bitpont.com/swap/base/eth/usdc/#swap-workspace')
  assert.equal(market?.bridge, 'https://www.bitpont.com/bridge/evm-56/usdc/base/usdc/#bridgeTicket')
  const other = resolveCryptoFunding(order, tron, now)
  assert.equal(other?.swap, 'https://www.bitpont.com/swap/tron/trx/usdt/#swap-workspace')
  assert.equal(other?.bridge, undefined)
  const { order_paid, ...latest } = base
  assert.deepEqual(resolveCryptoFunding(order, { ...latest, order_no: order.order_no }, now), market)
})

test('hide funding on checkout links, ambiguous tokens and invalid QR data', () => {
  for (const change of [
    { provider_type: 'bepusdt' }, { interaction_mode: 'redirect' }, { payment_id: 0 },
    { token_id: 'usdc' }, { token_id: 'base-usdc.e' }, { chain: 'ethereum' },
    { channel_type: 'dujiaopay' }, { token_id: 'tron-usdt', channel_type: 'tron-usdt' },
    { qr_code: 'https://example.org/' }, { wallet_address: '' }, { qr_code: tronAddress, wallet_address: tronAddress },
    { qr_code: '0x' + '0'.repeat(40), wallet_address: '0x' + '0'.repeat(40) },
    ...['', '0', '0.000000', '-5', '12e5', '12.1234567', '1 USDC'].map(chain_amount => ({ chain_amount })),
  ]) {
    assert.equal(resolveCryptoFunding(order, { ...base, ...change }, now), null)
  }
  assert.equal(resolveCryptoFunding(order, { ...tron, qr_code: address, wallet_address: address }, now), null)
})

test('suppress stale or paid attempts even when the previous QR is cached', () => {
  assert.equal(resolveCryptoFunding(null, base, now), null)
  assert.equal(resolveCryptoFunding(order, null, now), null)
  for (const status of ['paid', 'fulfilled', 'canceled', 'expired', '']) {
    assert.equal(resolveCryptoFunding({ ...order, status }, base, now), null)
  }
  for (const change of [{ order_no: 'different' }, { order_paid: true }, { expires_at: 'bad' }]) {
    assert.equal(resolveCryptoFunding(order, { ...base, ...change }, now), null)
  }
  assert.equal(resolveCryptoFunding(order, base, Date.parse(base.expires_at)), null)
  assert.equal(resolveCryptoFunding({ ...order, expires_at: new Date(now).toISOString() }, base, now), null)
  assert.equal(resolveCryptoFunding(order, base, Number.NaN), null)
})
