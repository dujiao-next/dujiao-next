import { computed, ref, shallowReactive, shallowRef, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminOrder, OrderDeletionTarget } from '@/api/types'
import { useAdminAuthStore } from '@/stores/auth'
import { notifyError, notifySuccess } from '@/utils/notify'

export const maxSelection = 500

// 跨页仅保留确认所需的快照，不缓存邮箱、交付内容等订单详情。
export interface OrderDeletionRow extends OrderDeletionTarget {
  total_amount: number
  currency: string
  paid: boolean
  paymentWarning: boolean
  childCount: number
}

export function needsPaymentReview(order: AdminOrder) {
  const count = order.successful_payment_count ?? 0
  return count > 1 || (count > 0 && ['pending_payment', 'canceled'].includes(order.status))
}

// 已收款但未交付完的订单不能删除，与后端拦截规则一致。
export function isDeletable(order: AdminOrder) {
  return !['paid', 'fulfilling', 'partially_delivered'].includes(order.status)
}

function snapshot(order: AdminOrder): OrderDeletionRow {
  const { id, order_no, status, updated_at, total_amount, currency } = order
  const successful_payment_count = order.successful_payment_count ?? 0
  return {
    id, order_no, status, updated_at, total_amount, currency, successful_payment_count,
    paid: !!order.paid_at || !['pending_payment', 'canceled'].includes(status),
    paymentWarning: needsPaymentReview(order),
    childCount: order.children?.length ?? 0,
  }
}

export function useOrderDeletion(orders: Ref<AdminOrder[]>, reload: () => Promise<void>) {
  const { t } = useI18n()
  const auth = useAdminAuthStore()
  const canDelete = computed(() => auth.hasPermission('POST:/admin/orders/batch-delete'))
  const selected = shallowReactive(new Map<number, OrderDeletionRow>())
  const review = shallowRef<OrderDeletionRow[]>([])
  const deleting = ref(false)
  const pageCount = computed(() => orders.value.filter(order => selected.has(order.id)).length)
  const otherPageCount = computed(() => selected.size - pageCount.value)
  const pageDeletable = computed(() => orders.value.filter(isDeletable).length)
  const pageSelection = computed(() =>
    pageCount.value === 0 ? false : pageCount.value === pageDeletable.value ? true : 'indeterminate')

  function toggle(rows: AdminOrder[], checked: boolean) {
    if (!canDelete.value || deleting.value || review.value.length) return
    if (!checked) {
      rows.forEach(row => selected.delete(row.id))
      return
    }
    const additions = rows.filter(row => isDeletable(row) && !selected.has(row.id))
    if (selected.size + additions.length > maxSelection) {
      notifyError(t('admin.orders.deletion.limit', { count: maxSelection }))
      return
    }
    additions.forEach(row => selected.set(row.id, snapshot(row)))
  }

  function openReview(single?: AdminOrder) {
    if (!canDelete.value || deleting.value || (single && !isDeletable(single))) return
    review.value = single ? [snapshot(single)] : Array.from(selected.values())
  }

  function reset() {
    if (deleting.value) return
    review.value = []
    selected.clear()
  }

  // 翻页时保留其他页的选择。重新读取时发现付款或状态变动，不能静默替换勾选时的快照。
  function reconcile(rows: AdminOrder[]) {
    for (const row of rows) {
      const previous = selected.get(row.id)
      if (previous && (previous.order_no !== row.order_no || previous.status !== row.status ||
        previous.updated_at !== row.updated_at || previous.successful_payment_count !== (row.successful_payment_count ?? 0))) {
        selected.delete(row.id)
      }
    }
  }

  async function submit(confirmation: string) {
    const rows = review.value
    if (!canDelete.value || deleting.value || !rows.length || confirmation !== `DELETE ${rows.length}`) return
    deleting.value = true
    try {
      const targets = rows.map(({ id, order_no, status, updated_at, successful_payment_count }) =>
        ({ id, order_no, status, updated_at, successful_payment_count }))
      const response = await adminAPI.batchDeleteOrders(targets, confirmation)
      rows.forEach(row => selected.delete(row.id))
      notifySuccess(t('admin.orders.deletion.success', { count: response.data.data.deleted_count }))
    } catch {
      // 请求层已提示具体错误。网络超时也可能已提交，重新拉取后必须重新勾选。
      selected.clear()
    } finally {
      review.value = []
      deleting.value = false
      await reload()
    }
  }

  return { canDelete, selected, review, deleting, pageDeletable, pageSelection, otherPageCount, toggle, openReview, reset, reconcile, submit }
}
