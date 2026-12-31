<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { notifyError, notifySuccess } from '@/utils/notify'

interface Row {
  local_sku_id: number
  upstream_stock: number
  upstream_is_active: boolean
  local_remaining?: number | null
  low_stock?: number | null
  stock_view?: {
    available: number
    locked: number
    balance_enabled: boolean
    balance_valid: boolean
    balance: string
    reserved: string
    floor: string
    currency: string
    balance_low: boolean
    stock_low: boolean
  }
}

const props = defineProps<{
  mappingId: number
  rows: Row[]
  skus?: { id: number, sku_code?: string }[]
}>()
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()
const label = (key: string) => t('productMappings.stockGuard.' + key)
const selected = ref(props.rows[0]?.local_sku_id)
const row = computed(() => props.rows.find(r => r.local_sku_id === selected.value) ?? props.rows[0])
const view = computed(() => row.value?.stock_view)
const remaining = ref('')
const low = ref('')
const enabled = ref(false)
const floor = ref('0')
const busy = ref(false)
const budgetChanged = computed(() => enabled.value !== !!view.value?.balance_enabled
  || (enabled.value && String(floor.value) !== String(view.value?.floor ?? 0)))
const units = (n: number) => n === -1 ? t('productMappings.import.unlimited') : n

watch(row, value => {
  selected.value = value?.local_sku_id
  remaining.value = String(value?.local_remaining ?? '')
  low.value = String(value?.low_stock ?? '')
  enabled.value = !!value?.stock_view?.balance_enabled
  floor.value = String(value?.stock_view?.floor ?? 0)
}, { immediate: true })

async function save() {
  const sku = row.value
  if (!sku || busy.value) return
  const cap = remaining.value === '' ? null : Number(remaining.value)
  const threshold = low.value === '' ? null : Number(low.value)
  if ([cap, threshold].some(n => n !== null && (!Number.isInteger(n) || n < 0 || n > 2147483647))
    || (cap !== null && sku.upstream_stock >= 0 && cap > sku.upstream_stock && cap !== sku.local_remaining)
    || (enabled.value && !/^\d{1,18}(\.\d{1,2})?$/.test(String(floor.value)))) {
    notifyError(label('invalid'))
    return
  }
  busy.value = true
  try {
    await adminAPI.updateMappingStock(props.mappingId, {
      local_sku_id: sku.local_sku_id,
      local_remaining: cap,
      expected_remaining: sku.local_remaining ?? null,
      low_stock: threshold,
      budget: budgetChanged.value || (enabled.value && sku.local_remaining === cap && sku.low_stock === threshold)
        ? {
            enabled: enabled.value,
            floor: enabled.value ? String(floor.value) : '0',
            expected_enabled: !!view.value?.balance_enabled,
            expected_floor: String(view.value?.floor ?? 0),
          }
        : undefined,
    })
    notifySuccess(label('saved'))
    emit('saved')
  } catch {
    notifyError(label('failed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <fieldset v-if="row" :disabled="busy" class="mt-5 space-y-3 rounded-lg border p-4 text-sm">
    <legend class="px-2 font-medium">{{ label('title') }}</legend>
    <div class="flex flex-wrap items-center gap-4">
      <label>SKU
        <select v-model="selected" class="ml-2 max-w-60 rounded-md border bg-background p-2">
          <option v-for="item in rows" :key="item.local_sku_id" :value="item.local_sku_id">
            {{ skus?.find(s => s.id === item.local_sku_id)?.sku_code || item.local_sku_id }}
          </option>
        </select>
      </label>
      <span>{{ label('upstream') }} {{ units(row.upstream_stock) }}</span>
      <span>{{ label('locked') }} {{ view?.locked ?? 0 }}</span>
      <strong>{{ label('available') }} {{ units(view?.available ?? (row.upstream_is_active ? row.upstream_stock : 0)) }}</strong>
      <span v-if="view?.stock_low" class="text-destructive">{{ label('lowStock') }}</span>
    </div>
    <div class="grid gap-3 sm:grid-cols-2">
      <label>{{ label('remaining') }}
        <Input v-model="remaining" type="number" min="0" step="1" :placeholder="label('follow')" />
      </label>
      <label>{{ label('low') }}
        <Input v-model="low" type="number" min="0" step="1" :placeholder="label('global')" />
      </label>
    </div>
    <label class="flex items-center gap-2">
      <Switch v-model="enabled" :aria-label="label('shared')" />
      {{ label('shared') }}
    </label>
    <label v-if="enabled" class="block max-w-sm">{{ label('floor') }}
      <Input v-model="floor" inputmode="decimal" />
    </label>
    <div v-if="view?.balance_enabled" class="flex flex-wrap gap-3">
      <span v-if="!view.balance_valid" class="text-destructive">{{ label('stale') }}</span>
      <template v-else>
        <span>{{ label('balance') }} {{ view.balance }} {{ view.currency }}</span>
        <span>{{ label('reserved') }} {{ view.reserved }} {{ view.currency }}</span>
        <span v-if="view.balance_low" class="text-destructive">{{ label('lowBalance') }}</span>
      </template>
    </div>
    <p class="text-xs text-muted-foreground">{{ label('hint') }}</p>
    <Button size="sm" type="button" :disabled="busy" @click="save">{{ label('save') }}</Button>
  </fieldset>
</template>
