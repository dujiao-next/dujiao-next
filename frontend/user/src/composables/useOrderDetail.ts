import { onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { userOrderAPI } from '../api'
import { debounceAsync } from '../utils/debounce'
import { isOrderPollable } from '../utils/status'
import { useConfirmDialog } from './useConfirmDialog'
import { toast } from './useToast'
import { useOrderDisplayHelpers } from './useOrderDisplayHelpers'

const POLL_INTERVAL_MS = 5000

/**
 * 已登录用户订单详情逻辑（classic + vault 共用）。
 */
export function useOrderDetail() {
  const route = useRoute()
  const router = useRouter()
  const { confirm: showConfirm } = useConfirmDialog()
  const { t } = useI18n()

  const loading = ref(true)
  const order = ref<any>(null)
  const fulfillmentDownloading = ref(false)
  const pollTimer = ref<number | null>(null)
  let pollInFlight = false
  // 请求序号：新请求发起、路由切换时推进，用于丢弃已过期的响应。
  let requestSeq = 0

  const helpers = useOrderDisplayHelpers(order)

  const handleDownloadFulfillment = async (orderNo: string) => {
    if (fulfillmentDownloading.value) return
    fulfillmentDownloading.value = true
    try {
      const res = await userOrderAPI.downloadFulfillment(orderNo)
      const blob = new Blob([res.data], { type: 'text/plain; charset=utf-8' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `fulfillment-${orderNo}.txt`
      a.click()
      URL.revokeObjectURL(url)
    } catch {} finally {
      fulfillmentDownloading.value = false
    }
  }

  const stopPolling = () => {
    if (pollTimer.value !== null) {
      window.clearInterval(pollTimer.value)
      pollTimer.value = null
    }
  }

  const startPolling = () => {
    if (pollTimer.value !== null) return
    if (!isOrderPollable(order.value)) return
    pollTimer.value = window.setInterval(() => {
      void pollOrder()
    }, POLL_INTERVAL_MS)
  }

  const syncPolling = () => {
    if (isOrderPollable(order.value)) {
      startPolling()
    } else {
      stopPolling()
    }
  }

  const loadOrder = async (options?: { silent?: boolean }) => {
    const seq = ++requestSeq
    const silent = options?.silent === true && order.value !== null
    if (!silent) {
      loading.value = true
    }
    try {
      const response = await userOrderAPI.detail(String(route.params.order_no || '').trim())
      if (seq !== requestSeq) return
      order.value = response.data.data
    } catch (error) {
      if (seq !== requestSeq) return
      if (!silent) {
        order.value = null
      }
    } finally {
      // 只有最新一次请求的完成才允许更新 loading 并同步轮询，过期响应直接丢弃
      if (seq === requestSeq) {
        loading.value = false
        syncPolling()
      }
    }
  }

  const pollOrder = async () => {
    if (pollInFlight) return
    pollInFlight = true
    try {
      await loadOrder({ silent: true })
    } finally {
      pollInFlight = false
    }
  }

  const debouncedLoadOrder = debounceAsync(loadOrder, 300)

  const cancelOrder = async () => {
    if (!order.value) return
    const confirmed = await showConfirm({
      title: t('orderDetail.cancel'),
      message: t('orderDetail.cancelConfirm'),
      confirmText: t('common.confirm'),
      cancelText: t('common.cancel'),
      variant: 'danger',
    })
    if (!confirmed) return
    try {
      await userOrderAPI.cancel(order.value.order_no)
      await debouncedLoadOrder()
    } catch {
      toast.error(t('orderDetail.cancelFailed'))
    }
  }

  watch(() => route.params.order_no, (orderNo) => {
    if (!orderNo) return
    stopPolling()
    void loadOrder()
  })

  onMounted(() => {
    if (!route.params.order_no) {
      router.push('/me/orders')
      return
    }
    void loadOrder()
  })

  onUnmounted(() => {
    requestSeq++
    stopPolling()
    debouncedLoadOrder.cancel()
  })

  return {
    loading,
    order,
    debouncedLoadOrder,
    cancelOrder,
    fulfillmentDownloading,
    handleDownloadFulfillment,
    ...helpers,
  }
}
