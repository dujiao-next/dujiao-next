export type TranslateFn = (...args: any[]) => string

export const orderStatusLabel = (t: TranslateFn, status?: string) => {
  if (!status) return '-'
  const map: Record<string, string> = {
    pending_payment: t('order.status.pending_payment'),
    paid: t('order.status.paid'),
    fulfilling: t('order.status.fulfilling'),
    partially_delivered: t('order.status.partially_delivered'),
    partially_refunded: t('order.status.partially_refunded'),
    delivered: t('order.status.delivered'),
    completed: t('order.status.completed'),
    expired: t('order.status.expired'),
    canceled: t('order.status.canceled'),
    refunded: t('order.status.refunded'),
  }
  return map[status] || status
}

// 终态：订单状态不会再变化。其余状态（待支付/已支付/处理中/部分交付）仍可能被
// 异步履约（上游采购、人工发货、回调等）或支付回调推进，详情页需要轮询刷新。
const TERMINAL_ORDER_STATUSES = new Set(['delivered', 'completed', 'canceled', 'expired', 'refunded', 'partially_refunded'])

export const isOrderStatusPollable = (status?: string) => {
  if (!status) return false
  return !TERMINAL_ORDER_STATUSES.has(String(status).toLowerCase())
}

export type PollableOrderLike = {
  status?: string
  children?: Array<{ status?: string } | null> | null
}

// 拆单场景：任一子单退款/部分退款时父单顶层状态会被置为 partially_refunded，
// 但其余兄弟子单可能仍在履约中；只要还有可推进的子单就继续轮询。
export const isOrderPollable = (order?: PollableOrderLike | null) => {
  if (!order) return false
  if (isOrderStatusPollable(order.status)) return true
  if (!Array.isArray(order.children)) return false
  return order.children.some((child) => isOrderStatusPollable(child?.status))
}

export type BadgeTone = 'success' | 'warning' | 'info' | 'danger' | 'accent' | 'neutral'

export const orderStatusVariant = (status?: string): BadgeTone => {
  switch (status) {
    case 'pending_payment':
    case 'partially_refunded':
      return 'warning'
    case 'paid':
    case 'delivered':
    case 'completed':
      return 'success'
    case 'partially_delivered':
    case 'refunded':
      return 'info'
    case 'fulfilling':
      return 'accent'
    case 'expired':
      return 'danger'
    case 'canceled':
    default:
      return 'neutral'
  }
}
