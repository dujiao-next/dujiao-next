<template>
  <details class="mt-4 w-full max-w-xl rounded-xl border bg-card p-3 text-left text-sm">
    <summary class="cursor-pointer font-medium">
      {{ t(funding.chain === 'base' ? 'payment.funding.base' : 'payment.funding.tron') }}
    </summary>
    <p class="mt-2 text-xs leading-relaxed text-muted-foreground">{{ t('payment.funding.notice') }}</p>
    <div class="mt-2 flex flex-col items-start gap-2">
      <a :href="funding.swap" target="_blank" rel="noopener noreferrer" class="underline underline-offset-2"
        @click="checkExpiry">
        {{ t(funding.chain === 'base' ? 'payment.funding.swapEth' : 'payment.funding.swapTrx') }}
      </a>
      <a v-if="funding.bridge" :href="funding.bridge" target="_blank" rel="noopener noreferrer"
        class="underline underline-offset-2" @click="checkExpiry">
        {{ t('payment.funding.bridge') }}
      </a>
    </div>
  </details>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAppStore } from '../../stores/app'
import type { CryptoFunding } from '../../utils/cryptoFunding'

const props = defineProps<{ funding: CryptoFunding }>()
const { t } = useI18n()
const appStore = useAppStore()

const checkExpiry = (event: MouseEvent) => {
  if (appStore.getServerTime() >= props.funding.expiresAt) event.preventDefault()
}
</script>
