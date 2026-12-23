import { defineStore } from 'pinia'
import { computed, ref } from 'vue'

export const useAdminBrandStore = defineStore('admin-brand', () => {
  const name = ref('')
  const shortName = computed(() => Array.from(name.value).slice(0, 2).join('') || 'D&J')

  function setName(value: unknown) {
    name.value = typeof value === 'string' ? value.trim() : ''
  }

  return { name, shortName, setName }
})
