<template>
  <Transition
    enter-active-class="transition duration-300 ease-out"
    enter-from-class="translate-y-full opacity-0"
    enter-to-class="translate-y-0 opacity-100"
    leave-active-class="transition duration-200 ease-in"
    leave-from-class="translate-y-0 opacity-100"
    leave-to-class="translate-y-full opacity-0">
    <div v-if="visible"
      class="lg:hidden fixed bottom-0 left-0 right-0 z-[45] bg-card/95 backdrop-blur-xl border-t shadow-2xl theme-safe-bottom">
      <div class="flex items-center" :class="$slots.shortcuts ? 'mx-auto max-w-2xl gap-2 px-3 py-2' : 'gap-3 px-4 py-3'">
        <slot name="shortcuts" />
        <!-- Price -->
        <div v-if="!$slots.shortcuts" class="flex-1 min-w-0">
          <span v-if="showMemberPrice" class="theme-price-sm text-amber-600 dark:text-amber-300 truncate block">
            {{ memberPriceDisplay }}
          </span>
          <span v-else-if="showSkuPromotionPrice" class="theme-price-sm text-rose-600 dark:text-rose-300 truncate block">
            {{ skuPromotionPriceDisplay }}
          </span>
          <span v-else-if="showSkuPrice" class="theme-price-sm text-primary truncate block">
            {{ skuPriceDisplay }}
          </span>
          <span v-else-if="showProductPromotionPrice" class="theme-price-sm text-rose-600 dark:text-rose-300 truncate block">
            {{ productPromotionPriceDisplay }}
          </span>
          <span v-else class="theme-price-sm text-primary truncate block">
            {{ productPriceDisplay }}
          </span>
        </div>
        <!-- Actions -->
        <Button v-if="!requiresLogin" variant="secondary" size="lg"
          :class="$slots.shortcuts ? 'h-12 flex-1 rounded-full px-2 text-[13px] font-semibold' : 'rounded-xl font-bold'"
          :disabled="!canPurchase" @click="$emit('addToCart')">
          {{ t('productDetail.addToCart') }}
        </Button>
        <Button size="lg"
          :class="$slots.shortcuts ? 'h-auto min-h-12 min-w-0 flex-[1.2] flex-col gap-0.5 rounded-full bg-foreground px-2 py-1 text-[13px] font-semibold leading-tight text-background hover:bg-foreground/85 sm:flex-row sm:gap-2' : 'rounded-xl font-bold'"
          :disabled="!requiresLogin && !canPurchase"
          @click="requiresLogin ? $emit('goLogin') : $emit('buyNow')">
          <span v-if="$slots.shortcuts" class="max-w-full whitespace-normal break-all font-bold tabular-nums">{{ productPriceDisplay }}</span>
          {{ t(requiresLogin ? 'productDetail.loginToBuy' : 'productDetail.buyNow') }}
        </Button>
      </div>
    </div>
  </Transition>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'

const { t } = useI18n()

defineProps<{
  visible: boolean
  requiresLogin: boolean
  canPurchase: boolean
  showMemberPrice?: boolean
  memberPriceDisplay?: string
  showSkuPromotionPrice?: boolean
  skuPromotionPriceDisplay?: string
  showSkuPrice?: boolean
  skuPriceDisplay?: string
  showProductPromotionPrice?: boolean
  productPromotionPriceDisplay?: string
  productPriceDisplay: string
}>()

defineEmits<{
  addToCart: []
  buyNow: []
  goLogin: []
}>()
</script>
