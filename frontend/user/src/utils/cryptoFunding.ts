type FundingOrder = {
  order_no: string
  status: string
  expires_at: string
}

type FundingPayment = {
  payment_id: number
  order_no?: string
  order_paid?: boolean
  provider_type: string
  interaction_mode: string
  chain: string
  channel_type: string
  token_id: string
  wallet_address: string
  qr_code: string
  chain_amount: string
  expires_at: string
}

export type CryptoFunding = {
  chain: 'base' | 'tron'
  swap: string
  bridge?: string
  expiresAt: number
}

export function resolveCryptoFunding(
  order: FundingOrder | null,
  payment: FundingPayment | null,
  now: number,
): CryptoFunding | null {
  if (!order?.order_no || order.status !== 'pending_payment' || !payment) return null
  if (payment.order_no !== undefined && payment.order_no !== order.order_no) return null
  // Only the latest-payment response omits order_paid. It must identify this order.
  if (payment.order_paid === undefined ? payment.order_no !== order.order_no : payment.order_paid !== false) return null
  if (!Number.isSafeInteger(payment.payment_id) || payment.payment_id <= 0 ||
    payment.provider_type !== 'dujiaopay' || payment.interaction_mode !== 'qr' ||
    payment.channel_type !== payment.token_id || payment.qr_code !== payment.wallet_address) return null

  const expiresAt = Math.min(Date.parse(order.expires_at), Date.parse(payment.expires_at))
  if (!Number.isFinite(expiresAt) || !Number.isFinite(now) || expiresAt <= now) return null
  const amount = payment.chain_amount
  if (typeof amount !== 'string' || !/^\d+(?:\.\d{1,6})?$/.test(amount) || !/[1-9]/.test(amount)) return null

  // Only link to a fixed market. The invoice address and amount must stay in the storefront.
  const address = payment.wallet_address
  if (typeof address !== 'string') return null
  if (payment.chain === 'base' && payment.token_id === 'base-usdc' &&
    /^0x[0-9a-f]{40}$/i.test(address) && !/^0x0{40}$/i.test(address)) {
    return {
      chain: 'base', expiresAt,
      swap: 'https://www.bitpont.com/swap/base/eth/usdc/#swap-workspace',
      bridge: 'https://www.bitpont.com/bridge/evm-56/usdc/base/usdc/#bridgeTicket',
    }
  }
  if (payment.chain === 'tron' && payment.token_id === 'tron-usdt' &&
    /^T[1-9A-HJ-NP-Za-km-z]{33}$/.test(address)) {
    return { chain: 'tron', expiresAt, swap: 'https://www.bitpont.com/swap/tron/trx/usdt/#swap-workspace' }
  }
  return null
}
