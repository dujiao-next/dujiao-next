import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { guestOrderAPI } from '../api'
import { debounceAsync } from '../utils/debounce'
import { clearGuestOrderAuth, loadGuestOrderAuth, saveGuestOrderAuth } from '../utils/guestOrderAuth'
import { resolveGuestOrderDetailViewState } from '../utils/guestOrderDetailState'
import { isOrderPollable } from '../utils/status'
import { useOrderDisplayHelpers } from './useOrderDisplayHelpers'

const POLL_INTERVAL_MS = 5000

/**
 * 游客订单详情逻辑（classic + vault 共用）。
 */
export function useGuestOrderDetail() {
  const route = useRoute()
  const router = useRouter()
  const { t } = useI18n()

  const loading = ref(true)
  const order = ref<any>(null)
  const authError = ref('')
  const auth = ref({
    email: '',
    order_password: '',
  })
  const fulfillmentDownloading = ref(false)
  const pollTimer = ref<number | null>(null)
  let pollInFlight = false
  // 请求序号：新请求发起、清空凭证、路由切换时推进，用于丢弃已过期的响应。
  let requestSeq = 0

  const helpers = useOrderDisplayHelpers(order)

  const handleDownloadFulfillment = async (orderNo: string) => {
    if (fulfillmentDownloading.value) return
    fulfillmentDownloading.value = true
    try {
      const res = await guestOrderAPI.downloadFulfillment(orderNo, {
        email: auth.value.email,
        order_password: auth.value.order_password,
      })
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

  const loadSavedAuth = () => {
    auth.value = loadGuestOrderAuth()
  }

  const hasAuth = computed(() => Boolean(auth.value.email && auth.value.order_password))
  const showAuthForm = computed(() => !hasAuth.value || authError.value !== '')
  const viewState = computed(() => resolveGuestOrderDetailViewState({
    loading: loading.value,
    order: order.value,
    showAuthForm: showAuthForm.value,
  }))

  const stopPolling = () => {
    if (pollTimer.value !== null) {
      window.clearInterval(pollTimer.value)
      pollTimer.value = null
    }
  }

  const startPolling = () => {
    if (pollTimer.value !== null) return
    if (!hasAuth.value || !isOrderPollable(order.value)) return
    pollTimer.value = window.setInterval(() => {
      void pollOrder()
    }, POLL_INTERVAL_MS)
  }

  const syncPolling = () => {
    if (hasAuth.value && isOrderPollable(order.value)) {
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
      if (!hasAuth.value) {
        if (seq !== requestSeq) return
        order.value = null
        authError.value = t('guestOrderDetail.authRequired')
        return
      }
      const response = await guestOrderAPI.detail(String(route.params.order_no || '').trim(), {
        email: auth.value.email,
        order_password: auth.value.order_password,
      })
      if (seq !== requestSeq) return
      order.value = response.data.data
      authError.value = ''
    } catch (error) {
      if (seq !== requestSeq) return
      if (!silent) {
        order.value = null
        authError.value = t('guestOrderDetail.authInvalid')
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

  const persistAuth = () => {
    saveGuestOrderAuth({
      email: auth.value.email,
      order_password: auth.value.order_password,
    })
  }

  const handleAuthSubmit = async () => {
    authError.value = ''
    if (!hasAuth.value) {
      authError.value = t('guestOrderDetail.authRequired')
      return
    }
    persistAuth()
    loading.value = true
    await debouncedLoadOrder()
  }

  const clearAuth = () => {
    // 推进序号使在途的静默轮询响应失效，避免回填已清空的订单或错误提示
    requestSeq++
    stopPolling()
    clearGuestOrderAuth()
    auth.value = { email: '', order_password: '' }
    order.value = null
    authError.value = t('guestOrderDetail.authRequired')
    loading.value = false
  }

  watch(() => route.params.order_no, (orderNo) => {
    if (!orderNo) return
    stopPolling()
    void loadOrder()
  })

  onMounted(() => {
    if (!route.params.order_no) {
      router.push('/guest/orders')
      return
    }
    loadSavedAuth()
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
    authError,
    auth,
    showAuthForm,
    viewState,
    handleAuthSubmit,
    clearAuth,
    fulfillmentDownloading,
    handleDownloadFulfillment,
    ...helpers,
  }
}
