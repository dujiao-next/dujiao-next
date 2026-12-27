<template>
  <section v-if="description || content" class="rounded-2xl bg-secondary/70 px-4 py-3 text-[13px] leading-relaxed">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 class="inline-flex items-center gap-1.5 font-semibold">
        <Info class="h-4 w-4 text-info" aria-hidden="true" />
        {{ t('productDetail.beforePurchase') }}
      </h3>
      <button v-if="content" type="button" class="inline-flex items-center gap-0.5 text-xs font-medium text-info hover:underline" @click="$emit('details')">
        {{ t('productDetail.readDetails') }}
        <ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
      </button>
    </div>
    <p v-for="line in lines" :key="line" class="mt-1.5 break-words text-foreground/80">{{ line }}</p>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight, Info } from 'lucide-vue-next'
import { processHtmlForDisplay } from '../../utils/content'

const props = defineProps<{ description: string; content: string }>()
defineEmits<{ details: [] }>()
const { t } = useI18n()

// 仅摘录现有文案。上游富文本先走详情页同一套清洗逻辑，摘要只渲染纯文本。
const lines = computed(() => {
  const template = document.createElement('template')
  template.innerHTML = processHtmlForDisplay(props.content)
  const headings = Array.from(template.content.querySelectorAll('h2,h3,h4,h5,h6'))
  const notice = headings.find(el => /^(购买前请确认|购买须知|購買前請確認|購買須知|Before you buy)$/i.test(el.textContent.trim()))
  const paragraphs = [props.description.trim()]
  if (!paragraphs[0]) {
    const intro = template.content.querySelector('p')?.textContent.trim()
    if (intro && intro.length <= 180) paragraphs.push(intro)
  }
  for (let el = notice?.nextElementSibling; el && !el.matches('h1,h2,h3,h4,h5,h6'); el = el.nextElementSibling) {
    const text = el.textContent.trim()
    if (text) paragraphs.push(text)
  }
  return [...new Set(paragraphs.filter(Boolean))]
})
</script>
