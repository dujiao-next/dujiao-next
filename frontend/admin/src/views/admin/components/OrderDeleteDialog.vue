<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { LoaderCircle, Trash2 } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import type { OrderDeletionRow } from '@/composables/useOrderDeletion'
import { formatMoney } from '@/utils/format'
import { orderStatusLabel } from '@/utils/status'

const props = defineProps<{ orders: OrderDeletionRow[]; busy: boolean }>()
const emit = defineEmits<{ cancel: []; confirm: [confirmation: string] }>()
const { t } = useI18n()
const confirmation = ref('')
const phrase = computed(() => `DELETE ${props.orders.length}`)
const children = computed(() => props.orders.reduce((sum, row) => sum + row.childCount, 0))
const paidCount = computed(() => props.orders.filter(row => row.paid).length)
const hasPaymentWarning = computed(() => props.orders.some(row => row.paymentWarning))
const hasUnpaidStatus = computed(() => props.orders.some(row => ['pending_payment', 'canceled'].includes(row.status)))
</script>

<template>
  <Dialog :open="true" @update:open="open => { if (!open && !busy) emit('cancel') }">
    <DialogContent class="max-h-[90dvh] w-[calc(100%-2rem)] max-w-xl overflow-y-auto rounded-lg">
      <DialogHeader class="pr-6">
        <DialogTitle>{{ t('admin.orders.deletion.title', { count: orders.length }, orders.length) }}</DialogTitle>
        <DialogDescription>{{ t('admin.orders.deletion.description', { children }) }}</DialogDescription>
      </DialogHeader>
      <div class="space-y-1.5 rounded-lg border border-destructive/25 bg-destructive/5 p-3 text-sm">
        <p v-if="hasPaymentWarning" class="font-semibold text-red-700 dark:text-red-400">{{ t('admin.orders.deletion.paymentWarning') }}</p>
        <p v-if="paidCount" class="font-medium text-red-700 dark:text-red-400">{{ t('admin.orders.deletion.paid', { count: paidCount }, paidCount) }}</p>
        <p>{{ t('admin.orders.deletion.warning') }}</p>
        <p v-if="hasUnpaidStatus">{{ t('admin.orders.deletion.pending') }}</p>
      </div>
      <ul class="max-h-[24dvh] divide-y divide-border overflow-y-auto rounded-lg border text-xs">
        <li v-for="row in orders" :key="row.id" class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5">
          <span class="min-w-0 flex-1 basis-40 break-all font-mono">{{ row.order_no }}</span>
          <span v-if="row.paymentWarning" class="font-medium text-red-700 dark:text-red-400">
            {{ t('admin.orders.deletion.payments', { count: row.successful_payment_count }, row.successful_payment_count) }}
          </span>
          <span class="text-muted-foreground">{{ orderStatusLabel(t, row.status) }}</span>
          <span class="font-mono tabular-nums">{{ formatMoney(row.total_amount, row.currency) }}</span>
        </li>
      </ul>
      <div class="space-y-2">
        <label for="confirm-order-deletion" class="text-sm">
          {{ t('admin.orders.deletion.typeToConfirm') }}
          <code class="select-all rounded bg-muted px-1.5 py-0.5 font-semibold">{{ phrase }}</code>
        </label>
        <Input
          id="confirm-order-deletion" v-model="confirmation" :disabled="busy" autocomplete="off"
          :spellcheck="false" class="font-mono" autocapitalize="off"
        />
      </div>
      <DialogFooter class="gap-2">
        <Button type="button" variant="outline" :disabled="busy" @click="emit('cancel')">
          {{ t('admin.common.cancel') }}
        </Button>
        <Button type="button" variant="destructive" :disabled="busy || confirmation !== phrase" @click="emit('confirm', confirmation)">
          <LoaderCircle v-if="busy" class="animate-spin" />
          <Trash2 v-else />
          {{ t(busy ? 'admin.orders.deletion.deleting' : 'admin.orders.deletion.confirm') }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
