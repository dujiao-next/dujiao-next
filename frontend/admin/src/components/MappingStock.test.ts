import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App } from 'vue'
import MappingStock from './MappingStock.vue'
import { adminAPI } from '@/api/admin'
import { notifyError } from '@/utils/notify'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/admin', () => ({ adminAPI: { updateMappingStock: vi.fn() } }))
vi.mock('@/utils/notify', () => ({ notifyError: vi.fn(), notifySuccess: vi.fn() }))

let app: App
let root: HTMLElement
beforeEach(() => {
  vi.clearAllMocks()
  root = document.createElement('div')
  app = createApp(MappingStock, {
    mappingId: 5,
    rows: [{ local_sku_id: 7, upstream_stock: 2, upstream_is_active: true, local_remaining: 1 }],
  })
  app.mount(root)
})
afterEach(() => app.unmount())

async function submit(value: string) {
  const input = root.querySelector('input')!
  input.value = value
  input.dispatchEvent(new Event('input'))
  await nextTick()
  root.querySelector<HTMLButtonElement>('button:not([role="switch"])')!.click()
  await nextTick()
}

it('rejects a cap above upstream stock', async () => {
  await submit('3')
  expect(notifyError).toHaveBeenCalled()
  expect(adminAPI.updateMappingStock).not.toHaveBeenCalled()
})

it.each([['0', 0], ['', null]])('distinguishes zero from following upstream (%s)', async (value, cap) => {
  await submit(value)
  expect(adminAPI.updateMappingStock).toHaveBeenCalledWith(5, expect.objectContaining({
    local_sku_id: 7, local_remaining: cap, expected_remaining: 1,
  }))
})
