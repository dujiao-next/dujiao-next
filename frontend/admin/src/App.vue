<script setup lang="ts">
import { watchEffect } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAdminBrandStore } from '@/stores/adminBrand'
import { RouterView } from 'vue-router'
import NoticeHost from '@/components/NoticeHost.vue'
import ConfirmDialogHost from '@/components/ConfirmDialogHost.vue'
import ReloginDialogHost from '@/components/ReloginDialogHost.vue'

const brand = useAdminBrandStore()
const { t } = useI18n()
watchEffect(() => {
  document.title = brand.name || t('admin.brand')
})
</script>

<template>
  <RouterView />
  <NoticeHost />
  <ConfirmDialogHost />
  <ReloginDialogHost />
</template>
