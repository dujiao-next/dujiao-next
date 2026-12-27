<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <button
        type="button"
        class="inline-flex shrink-0 items-center justify-center transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary"
        :class="inBar
          ? 'min-h-11 min-w-11 flex-col gap-0.5 rounded-lg text-[11px] hover:bg-muted'
          : 'h-11 min-w-11 gap-2 rounded-full bg-foreground px-3 text-sm font-medium text-background shadow-lg hover:bg-foreground/85 lg:px-4'"
        :aria-label="t('bottomNav.support')"
      >
        <Headset class="size-5" aria-hidden="true" />
        <span :class="!inBar && 'max-lg:sr-only'">{{ t('bottomNav.support') }}</span>
      </button>
    </PopoverTrigger>
    <PopoverContent
      side="top" :align="inBar ? 'start' : 'end'" :side-offset="12" :collision-padding="12"
      :aria-label="t('footer.contact')"
      class="z-[55] max-h-[var(--reka-popover-content-available-height)] w-72 max-w-[calc(100vw-1.5rem)] overflow-y-auto rounded-2xl bg-card p-2 text-foreground shadow-xl"
    >
      <div class="flex items-center justify-between pl-2">
        <h2 class="text-sm font-semibold">{{ t('footer.contact') }}</h2>
        <Button type="button" variant="ghost" size="icon-sm" class="rounded-full" :aria-label="t('announcement.close')" @click="open = false">
          <X />
        </Button>
      </div>
      <div v-if="links.length" class="mb-1 border-b py-1">
        <a v-for="link in links" :key="link.kind + link.url + link.name" :href="link.url"
          :target="link.url.startsWith('http') ? '_blank' : undefined" rel="noopener noreferrer"
          :class="itemClass" @click="open = false">
          <span class="grid size-8 shrink-0 place-items-center rounded-full bg-secondary">
            <component :is="icons[link.kind]" class="size-4" :class="colors[link.kind]" aria-hidden="true" />
          </span>
          <span class="min-w-0 flex-1 break-words">{{ link.name || t(labels[link.kind]) }}</span>
          <ArrowUpRight class="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        </a>
      </div>
      <RouterLink :to="auth.isAuthenticated ? '/me/orders' : '/guest/orders'" :class="itemClass" @click="open = false">
        <ClipboardList class="mx-2 size-4" aria-hidden="true" />
        <span class="flex-1">{{ t(auth.isAuthenticated ? 'personalCenter.tabs.orders' : 'navbar.guestOrders') }}</span>
        <ChevronRight class="size-4 text-muted-foreground" aria-hidden="true" />
      </RouterLink>
      <RouterLink v-if="guide && blogEnabled" :to="{ name: 'blog-detail', params: { slug: guide } }" :class="itemClass" @click="open = false">
        <BookOpen class="mx-2 size-4" aria-hidden="true" />
        <span class="flex-1">{{ t('footer.guide') }}</span>
        <ChevronRight class="size-4 text-muted-foreground" aria-hidden="true" />
      </RouterLink>
    </PopoverContent>
  </Popover>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowUpRight, BookOpen, ChevronRight, ClipboardList, Headset, Mail, MessageCircle, MessagesSquare, Send, X } from 'lucide-vue-next'
import { Button } from './ui/button'
import { Popover, PopoverContent, PopoverTrigger } from './ui/popover'
import { useAppStore } from '../stores/app'
import { useUserAuthStore } from '../stores/userAuth'
import { useLocalized } from '../composables/useProduct'
import { postAPI } from '../api'
import { supportLinks } from '../utils/storefrontSupport'

defineProps<{ inBar?: boolean }>()
const { t, locale } = useI18n()
const { getLocalizedText } = useLocalized()
const route = useRoute()
const app = useAppStore()
const auth = useUserAuthStore()
const open = ref(false)
const links = computed(() => supportLinks(app.config?.contact))
const itemClass = 'flex min-h-11 items-center gap-2.5 rounded-xl px-2 py-1.5 text-sm transition-colors hover:bg-secondary focus-visible:bg-secondary'
const icons = { custom: MessagesSquare, telegram: Send, whatsapp: MessageCircle, email: Mail, support_url: Headset }
const colors = { custom: 'text-blue-500', telegram: 'text-sky-500', whatsapp: 'text-emerald-500', email: 'text-amber-500', support_url: 'text-violet-500' }
const labels = { custom: 'footer.contact', telegram: 'footer.telegram', whatsapp: 'footer.whatsapp', email: 'footer.email', support_url: 'footer.supportUrl' }

// 只在用户展开客服时查找已发布的教程，不固定某个站点的文章地址。
const blogEnabled = computed(() => app.config?.nav_config?.builtin?.blog !== false)
const guide = ref<string>()
watch(() => route.fullPath, () => { open.value = false })
watch([open, locale], async ([visible, lang], [, previous]) => {
  if (lang !== previous) guide.value = undefined
  if (!visible || !blogEnabled.value || guide.value !== undefined) return
  const title = t('footer.guide')
  try {
    const { data } = await postAPI.list({ type: 'blog', search: title, page_size: 5 })
    const post = data.data?.find((item: { title: unknown }) => getLocalizedText(item.title).includes(title))
    if (lang === locale.value) guide.value = post?.slug || ''
  } catch {
    // 教程不可用时仍可查单和联系客服。
  }
})
</script>
