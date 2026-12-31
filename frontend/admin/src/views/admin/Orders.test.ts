import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, ref, type App } from 'vue'
import { adminAPI } from '@/api/admin'
import type { AdminOrder } from '@/api/types'
import { maxSelection, useOrderDeletion } from '@/composables/useOrderDeletion'
import i18n from '@/i18n'
import { notifyError, notifySuccess } from '@/utils/notify'
import Orders from './Orders.vue'

const state = vi.hoisted(() => ({ allowed: true }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }) }))
vi.mock('@/stores/auth', () => ({ useAdminAuthStore: () => ({
  hasPermission: (key: string) => state.allowed && key === 'POST:/admin/orders/batch-delete',
}) }))
vi.mock('@/api/admin', () => ({
  adminAPI: { getOrders: vi.fn(), getSettings: vi.fn(), batchDeleteOrders: vi.fn() },
}))
vi.mock('@/utils/notify', () => ({ notifyError: vi.fn(), notifySuccess: vi.fn() }))
vi.mock('./components/OrderDetailDialog.vue', () => ({ default: { template: '<div />' } }))
vi.mock('./components/OrderFulfillmentModal.vue', () => ({ default: { template: '<div />' } }))

const order = (id: number, status = 'canceled', successful_payment_count = 0) => ({
  id, order_no: `DJ-${id}`, status, successful_payment_count, updated_at: '2026-12-23T04:00:00.123456Z',
})
type OrderRow = ReturnType<typeof order> & { children?: Pick<AdminOrder, 'status'>[] }
const page = (n: number, rows: OrderRow[], totalPage = 2) => ({
  data: {
    data: rows.map(row => ({
      ...row, total_amount: 28, currency: 'CNY', guest_email: 'private@example.test',
      items: [], children: row.children ?? [{ status: row.status }], created_at: row.updated_at,
    })),
    pagination: { page: n, page_size: 20, total: totalPage * 20, total_page: totalPage },
  },
})

let app: App
let root: HTMLDivElement

async function mount() {
  root = document.createElement('div')
  document.body.appendChild(root)
  app = createApp(Orders)
  app.use(i18n)
  app.mount(root)
  await vi.waitFor(() => expect(root.textContent).toContain('DJ-1'))
}

function button(text: string) {
  const btn = [...document.querySelectorAll('button')].find(node => node.textContent?.trim() === text)
  expect(btn, text).toBeDefined()
  return btn!
}

function byLabel(label: string) {
  const btn = root.querySelector<HTMLButtonElement>(`[aria-label="${label}"]`)
  expect(btn, label).toBeTruthy()
  return btn!
}

async function type(input: HTMLInputElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  await nextTick()
  await nextTick()
}

beforeEach(() => {
  state.allowed = true
  vi.resetAllMocks()
  vi.mocked(adminAPI.getSettings).mockResolvedValue({ data: { data: {} } })
  vi.mocked(adminAPI.getOrders).mockImplementation(async params =>
    params?.page === 2 ? page(2, [order(3, 'completed')]) : page(1, [order(1), order(2)]))
  vi.mocked(adminAPI.batchDeleteOrders).mockResolvedValue({ data: { data: { deleted_count: 1 } } })
})

afterEach(() => {
  app?.unmount()
  root?.remove()
  i18n.global.locale.value = 'zh-CN'
})

describe('permanent order deletion', () => {
  it('hides all deletion controls without the dedicated permission', async () => {
    state.allowed = false
    await mount()
    expect(root.querySelector('[role="checkbox"]')).toBeNull()
    expect(root.querySelector('[aria-label*="永久删除"]')).toBeNull()
  })

  it('preserves selection across pages and submits only reviewed snapshots once', async () => {
    await mount()
    expect(adminAPI.getSettings).not.toHaveBeenCalled()
    byLabel('全选当前页').click()
    await nextTick()
    expect(root.textContent).toContain('已选 2 笔订单')
    expect(root.textContent).not.toContain('在其他页')
    byLabel('选择订单 DJ-2').click()
    await nextTick()
    expect(byLabel('全选当前页').getAttribute('aria-checked')).toBe('mixed')
    button('下一页').click()
    await vi.waitFor(() => expect(root.textContent).toContain('DJ-3'))
    expect(root.textContent).toContain('其中 1 笔在其他页')
    expect(byLabel('全选当前页').getAttribute('aria-checked')).toBe('false')
    byLabel('全选当前页').click()
    await nextTick()
    button('永久删除所选订单').click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeTruthy())
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.textContent).toContain('DJ-1')
    expect(dialog.textContent).toContain('DJ-3')
    expect(dialog.textContent).not.toContain('DJ-2')
    expect(dialog.textContent).toContain('其中 1 笔已付款')
    expect(dialog.textContent).toContain('另含 2 笔子订单')
    const input = dialog.querySelector('input')!
    const submit = button('永久删除')
    await type(input, 'DELETE 1')
    expect(submit.disabled).toBe(true)
    await type(input, 'DELETE 2')
    expect(submit.disabled).toBe(false)
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(2, [], 1))
    vi.mocked(adminAPI.batchDeleteOrders).mockResolvedValueOnce({ data: { data: { deleted_count: 2 } } })
    submit.click()
    submit.click()
    await vi.waitFor(() => expect(adminAPI.getOrders).toHaveBeenCalledTimes(4))
    expect(adminAPI.getOrders).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1 }))
    expect(adminAPI.batchDeleteOrders).toHaveBeenCalledTimes(1)
    expect(adminAPI.batchDeleteOrders).toHaveBeenCalledWith([order(1), order(3, 'completed')], 'DELETE 2')
    expect(notifySuccess).toHaveBeenCalledWith(expect.stringContaining('2 笔订单'))
    expect(root.textContent).not.toContain('永久删除所选订单')
  })

  it('cancels without submitting and discards selection immediately on filter changes', async () => {
    await mount()
    byLabel('全选当前页').click()
    await nextTick()
    byLabel('永久删除订单 DJ-1').click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeTruthy())
    expect(document.querySelector('[role="dialog"]')?.textContent).not.toContain('DJ-2')
    button('取消').click()
    await nextTick()
    expect(adminAPI.batchDeleteOrders).not.toHaveBeenCalled()
    expect(root.textContent).toContain('永久删除所选订单')
    await type(root.querySelector<HTMLInputElement>('input[placeholder="订单号"]')!, '5678')
    expect(root.textContent).not.toContain('永久删除所选订单')
    await vi.waitFor(() => expect(adminAPI.getOrders).toHaveBeenLastCalledWith(expect.objectContaining({ order_no: '5678' })))
    expect(byLabel('全选当前页').getAttribute('aria-checked')).toBe('false')
  })

  it('requires a new selection after a rejected batch and refreshes current data', async () => {
    await mount()
    byLabel('选择订单 DJ-1').click()
    await nextTick()
    button('永久删除所选订单').click()
    await vi.waitFor(() => expect(document.querySelector('#confirm-order-deletion')).toBeTruthy())
    await type(document.querySelector<HTMLInputElement>('#confirm-order-deletion')!, 'DELETE 1')
    vi.mocked(adminAPI.batchDeleteOrders).mockRejectedValueOnce(new Error('order changed'))
    button('永久删除').click()
    await vi.waitFor(() => expect(adminAPI.getOrders).toHaveBeenCalledTimes(2))
    expect(notifySuccess).not.toHaveBeenCalled()
    expect(root.textContent).not.toContain('永久删除所选订单')
    expect(document.querySelector('[role="dialog"]')).toBeNull()
  })

  it('removes stale snapshots on refresh and keeps unchanged rows selected', async () => {
    await mount()
    byLabel('全选当前页').click()
    await nextTick()
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(1, [order(1, 'paid'), order(2)]))
    button('刷新').click()
    await vi.waitFor(() => expect(root.textContent).toContain('已选 1 笔订单'))
    expect(byLabel('选择订单 DJ-1').getAttribute('aria-checked')).toBe('false')
    expect(byLabel('选择订单 DJ-2').getAttribute('aria-checked')).toBe('true')
    expect(adminAPI.batchDeleteOrders).not.toHaveBeenCalled()
  })

  it('flags canceled orders with a successful payment and drops selections on late payment', async () => {
    await mount()
    byLabel('选择订单 DJ-1').click()
    await nextTick()
    const late = order(1, 'canceled', 1)
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(1, [late, order(2, 'pending_payment')]))
    button('刷新').click()
    await vi.waitFor(() => expect(root.textContent).toContain('需核对收款'))
    expect(root.textContent).not.toContain('更新状态')
    expect(byLabel('选择订单 DJ-1').getAttribute('aria-checked')).toBe('false')
    byLabel('永久删除订单 DJ-1').click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')?.textContent).toContain('成功收款 1 次'))
    expect(document.querySelector('[role="dialog"]')?.textContent).not.toContain('其中 1 笔已付款')
    await type(document.querySelector<HTMLInputElement>('#confirm-order-deletion')!, 'DELETE 1')
    button('永久删除').click()
    await vi.waitFor(() => expect(adminAPI.batchDeleteOrders).toHaveBeenCalledWith([late], 'DELETE 1'))
  })

  it('deletes only the explicitly opened row even with other orders selected', async () => {
    await mount()
    byLabel('选择订单 DJ-2').click()
    await nextTick()
    byLabel('永久删除订单 DJ-1').click()
    await vi.waitFor(() => expect(document.querySelector('#confirm-order-deletion')).toBeTruthy())
    await type(document.querySelector<HTMLInputElement>('#confirm-order-deletion')!, 'DELETE 1')
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(1, [order(2)]))
    button('永久删除').click()
    await vi.waitFor(() => expect(root.textContent).not.toContain('DJ-1'))
    expect(adminAPI.batchDeleteOrders).toHaveBeenCalledWith([order(1)], 'DELETE 1')
    expect(byLabel('选择订单 DJ-2').getAttribute('aria-checked')).toBe('true')
  })

  it('blocks paid orders that are not fully delivered but still selects the rest of the page', async () => {
    const blocked = ['paid', 'fulfilling', 'partially_delivered'].map((status, i) => order(i + 10, status))
    vi.mocked(adminAPI.getOrders).mockResolvedValue(page(1, [order(1), ...blocked, order(2, 'partially_refunded')]))
    await mount()
    for (const row of blocked) {
      expect(byLabel(`选择订单 ${row.order_no}`).disabled).toBe(true)
      expect(byLabel(`永久删除订单 ${row.order_no}`).disabled).toBe(true)
      expect(byLabel(`永久删除订单 ${row.order_no}`).title).toContain('请先发货或退款')
    }
    byLabel('全选当前页').click()
    await nextTick()
    expect(root.textContent).toContain('已选 2 笔订单')
    expect(byLabel('全选当前页').getAttribute('aria-checked')).toBe('true')
    byLabel('全选当前页').click()
    await nextTick()
    expect(root.textContent).not.toContain('永久删除所选订单')
  })

  it('checks every sibling of a refunded child and drops stale selections when only a child changes', async () => {
    const split = (id: number, status: string) => ({
      ...order(id, 'partially_refunded'), children: [{ status: 'refunded' }, { status }],
    })
    const blocked = ['paid', 'fulfilling', 'partially_delivered'].map((status, i) => split(i + 2, status))
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(1, [split(1, 'delivered'), ...blocked]))
    await mount()
    for (const row of blocked) {
      expect(byLabel(`选择订单 ${row.order_no}`).disabled).toBe(true)
      expect(byLabel(`永久删除订单 ${row.order_no}`).disabled).toBe(true)
    }
    byLabel('全选当前页').click()
    await nextTick()
    expect(root.textContent).toContain('已选 1 笔订单')
    expect(byLabel('选择订单 DJ-1').getAttribute('aria-checked')).toBe('true')
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(1, [split(1, 'fulfilling'), ...blocked]))
    button('刷新').click()
    await vi.waitFor(() => expect(root.textContent).not.toContain('永久删除所选订单'))
    expect(byLabel('全选当前页').disabled).toBe(true)
    expect(byLabel('选择订单 DJ-1').getAttribute('aria-checked')).toBe('false')
  })

  it('uses the correct English counts for the selection, dialog, payments and success message', async () => {
    i18n.global.locale.value = 'en-US'
    vi.mocked(adminAPI.getOrders).mockResolvedValueOnce(page(1, [
      order(1, 'completed', 2), order(2, 'delivered'), order(3, 'canceled', 1),
    ]))
    vi.mocked(adminAPI.batchDeleteOrders).mockResolvedValueOnce({ data: { data: { deleted_count: 3 } } })
    await mount()
    byLabel('Select order DJ-1').click()
    await nextTick()
    expect(root.textContent).toContain('1 order selected')
    byLabel('Select this page').click()
    await nextTick()
    expect(root.textContent).toContain('3 orders selected')
    button('Delete selected orders permanently').click()
    await vi.waitFor(() => expect(document.querySelector('#confirm-order-deletion')).toBeTruthy())
    const dialog = document.querySelector('[role="dialog"]')!
    expect(dialog.textContent).toContain('Permanently delete 3 orders?')
    expect(dialog.textContent).toContain('This selection includes 2 paid orders.')
    const labels = [...dialog.querySelectorAll('li span')].map(span => span.textContent)
    expect(labels).toContain('2 successful payments')
    expect(labels).toContain('1 successful payment')
    await type(dialog.querySelector('input')!, 'DELETE 3')
    button('Delete permanently').click()
    await vi.waitFor(() => expect(notifySuccess).toHaveBeenCalledWith('Permanently deleted 3 orders and their related records.'))
  })

  it('never partially selects a page that would exceed the batch limit', () => {
    root = document.createElement('div')
    let deletion!: ReturnType<typeof useOrderDeletion>
    app = createApp({
      setup() {
        deletion = useOrderDeletion(ref([]), async () => {})
        return () => null
      },
    })
    app.use(i18n)
    app.mount(root)
    const rows = (start: number, count: number) =>
      Array.from({ length: count }, (_, index) => order(start + index) as AdminOrder)
    deletion.toggle(rows(1, maxSelection - 1), true)
    deletion.toggle(rows(maxSelection, 2), true)
    expect(deletion.selected.size).toBe(maxSelection - 1)
    expect(notifyError).toHaveBeenCalledWith(expect.stringContaining(String(maxSelection)))
    deletion.toggle(rows(maxSelection, 1), true)
    expect(deletion.selected.size).toBe(maxSelection)
  })
})
