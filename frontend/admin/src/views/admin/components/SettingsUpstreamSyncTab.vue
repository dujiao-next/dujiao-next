<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { notifyError, notifySuccess } from '@/utils/notify'

const { t } = useI18n()

const loading = ref(false)
const submitting = ref(false)

const loaded = ref(false)
const profit = reactive({
  enabled: false,
  minimum: 5,
  margin: 5,
  rate: 0,
  fixed: 0,
})

const hundredths = (value: unknown) => {
  const text = String(value)
  if (!/^\d{1,7}(?:\.\d{1,2})?$/.test(text)) return NaN
  const [whole, fraction = ''] = text.split('.')
  return Number(whole) * 100 + Number(fraction.padEnd(2, '0'))
}

const form = reactive({
  interval_minutes: 5,
  pre_order_stock_check_enabled: true,
  sync_page_size: 50,
  sync_max_pages: 200,
  sync_conn_concurrency: 3,
})

const clamp = (value: unknown, min: number, max: number, fallback: number) => {
  const parsed = Number(value)
  if (Number.isNaN(parsed)) return fallback
  if (parsed < min) return min
  if (parsed > max) return max
  return parsed
}

const loadConfig = async () => {
  loading.value = true
  try {
    const res = await adminAPI.getSettings({ key: 'upstream_sync_config' })
    const data = res.data?.data as Record<string, unknown> | undefined
    if (data) {
      profit.enabled = data.profit_guard_enabled === true
      profit.minimum = Number(data.min_profit_cents ?? 500) / 100
      profit.margin = Number(data.min_margin_bps ?? 500) / 100
      profit.rate = Number(data.estimated_fee_bps ?? 0) / 100
      profit.fixed = Number(data.estimated_fixed_fee_cents ?? 0) / 100
      form.interval_minutes = clamp(data.interval_minutes, 5, 1440, 5)
      form.pre_order_stock_check_enabled = data.pre_order_stock_check_enabled !== false
      form.sync_page_size = clamp(data.sync_page_size, 10, 200, 50)
      form.sync_max_pages = clamp(data.sync_max_pages, 10, 500, 200)
      form.sync_conn_concurrency = clamp(data.sync_conn_concurrency, 1, 10, 3)
    }
    loaded.value = true
  } catch {
    notifyError(t('admin.settings.upstreamSync.profit.loadFailed'))
  } finally {
    loading.value = false
  }
}

const save = async () => {
  if (!loaded.value) {
    notifyError(t('admin.settings.upstreamSync.profit.loadFailed'))
    return
  }
  const minimum = hundredths(profit.minimum)
  const margin = hundredths(profit.margin)
  const rate = hundredths(profit.rate)
  const fixed = hundredths(profit.fixed)
  if (![minimum, margin, rate, fixed].every(Number.isFinite) ||
      minimum > 100000000 || fixed > 100000000 || margin + rate >= 10000) {
    notifyError(t('admin.settings.upstreamSync.profit.invalid'))
    return
  }
  submitting.value = true
  try {
    const normalized = {
      profit_guard_enabled: profit.enabled,
      min_profit_cents: minimum,
      min_margin_bps: margin,
      estimated_fee_bps: rate,
      estimated_fixed_fee_cents: fixed,
      interval_minutes: clamp(form.interval_minutes, 5, 1440, 5),
      pre_order_stock_check_enabled: form.pre_order_stock_check_enabled,
      sync_page_size: clamp(form.sync_page_size, 10, 200, 50),
      sync_max_pages: clamp(form.sync_max_pages, 10, 500, 200),
      sync_conn_concurrency: clamp(form.sync_conn_concurrency, 1, 10, 3),
    }
    form.interval_minutes = normalized.interval_minutes
    form.sync_page_size = normalized.sync_page_size
    form.sync_max_pages = normalized.sync_max_pages
    form.sync_conn_concurrency = normalized.sync_conn_concurrency
    await adminAPI.updateSettings({
      key: 'upstream_sync_config',
      value: normalized,
    })
    notifySuccess(t('admin.settings.alerts.saveSuccess'))
  } catch (err) {
    const known = err as Error & { __notified?: boolean }
    if (!known?.__notified) {
      notifyError(known?.message || t('admin.settings.alerts.saveFailed'))
    }
  } finally {
    submitting.value = false
  }
}

defineExpose({ save, submitting })

onMounted(() => {
  loadConfig()
})
</script>

<template>
  <div class="space-y-6">
    <div class="rounded-lg border p-6">
      <h2 class="text-lg font-semibold">{{ t('admin.settings.upstreamSync.title') }}</h2>
      <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.subtitle') }}</p>
    </div>

    <div class="rounded-lg border p-6 space-y-4">
      <div>
        <h3 class="text-sm font-semibold">{{ t('admin.settings.upstreamSync.interval.title') }}</h3>
        <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.interval.subtitle') }}</p>
      </div>
      <div class="space-y-1">
        <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.upstreamSync.interval.minutesLabel') }}</label>
        <Input v-model.number="form.interval_minutes" type="number" min="5" max="1440" />
        <p class="text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.interval.minutesHint') }}</p>
      </div>
      <div class="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">
        {{ t('admin.settings.upstreamSync.interval.restartHint') }}
      </div>
    </div>

    <div class="rounded-lg border p-6 space-y-4">
      <div>
        <h3 class="text-sm font-semibold">{{ t('admin.settings.upstreamSync.preOrderCheck.title') }}</h3>
        <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.preOrderCheck.subtitle') }}</p>
      </div>
      <div class="flex items-center gap-3">
        <Switch v-model="form.pre_order_stock_check_enabled" />
        <Label class="text-sm font-medium">{{ t('admin.settings.upstreamSync.preOrderCheck.enabled') }}</Label>
      </div>
      <p class="text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.preOrderCheck.enabledHint') }}</p>
    </div>

    <section class="rounded-lg border p-6 space-y-4">
      <div class="flex items-center justify-between gap-4">
        <Label for="profit-guard" class="text-sm font-semibold">{{ t('admin.settings.upstreamSync.profit.title') }}</Label>
        <Switch id="profit-guard" v-model="profit.enabled" />
      </div>
      <p class="text-xs leading-5 text-muted-foreground">{{ t('admin.settings.upstreamSync.profit.hint') }}</p>
      <div v-if="profit.enabled" class="grid gap-4 sm:grid-cols-2">
        <div class="space-y-2">
          <Label for="profit-minimum">{{ t('admin.settings.upstreamSync.profit.minimum') }}</Label>
          <Input id="profit-minimum" v-model.number="profit.minimum" type="number" min="0" max="1000000" step="0.01" />
        </div>
        <div class="space-y-2">
          <Label for="profit-margin">{{ t('admin.settings.upstreamSync.profit.margin') }}</Label>
          <Input id="profit-margin" v-model.number="profit.margin" type="number" min="0" max="99.99" step="0.01" />
        </div>
        <div class="space-y-2">
          <Label for="profit-rate">{{ t('admin.settings.upstreamSync.profit.rate') }}</Label>
          <Input id="profit-rate" v-model.number="profit.rate" type="number" min="0" max="99.99" step="0.01" />
        </div>
        <div class="space-y-2">
          <Label for="profit-fixed">{{ t('admin.settings.upstreamSync.profit.fixed') }}</Label>
          <Input id="profit-fixed" v-model.number="profit.fixed" type="number" min="0" max="1000000" step="0.01" />
        </div>
      </div>
      <p v-if="profit.enabled" class="rounded-md bg-muted px-3 py-2 text-xs leading-5">{{ t('admin.settings.upstreamSync.profit.note') }}</p>
    </section>

    <div class="rounded-lg border p-6 space-y-4">
      <div>
        <h3 class="text-sm font-semibold">{{ t('admin.settings.upstreamSync.pageSize.title') }}</h3>
        <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.pageSize.subtitle') }}</p>
      </div>
      <div class="space-y-1">
        <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.upstreamSync.pageSize.label') }}</label>
        <Input v-model.number="form.sync_page_size" type="number" min="10" max="200" />
        <p class="text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.pageSize.hint') }}</p>
      </div>
    </div>

    <div class="rounded-lg border p-6 space-y-4">
      <div>
        <h3 class="text-sm font-semibold">{{ t('admin.settings.upstreamSync.maxPages.title') }}</h3>
        <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.maxPages.subtitle') }}</p>
      </div>
      <div class="space-y-1">
        <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.upstreamSync.maxPages.label') }}</label>
        <Input v-model.number="form.sync_max_pages" type="number" min="10" max="500" />
        <p class="text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.maxPages.hint') }}</p>
      </div>
    </div>

    <div class="rounded-lg border p-6 space-y-4">
      <div>
        <h3 class="text-sm font-semibold">{{ t('admin.settings.upstreamSync.concurrency.title') }}</h3>
        <p class="mt-1 text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.concurrency.subtitle') }}</p>
      </div>
      <div class="space-y-1">
        <label class="text-xs font-medium text-muted-foreground">{{ t('admin.settings.upstreamSync.concurrency.label') }}</label>
        <Input v-model.number="form.sync_conn_concurrency" type="number" min="1" max="10" />
        <p class="text-xs text-muted-foreground">{{ t('admin.settings.upstreamSync.concurrency.hint') }}</p>
      </div>
    </div>
  </div>
</template>
