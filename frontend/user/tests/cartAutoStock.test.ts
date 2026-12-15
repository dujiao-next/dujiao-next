import test from 'node:test'
import assert from 'node:assert/strict'
import { createPinia } from 'pinia'
import { useCartStore } from '../src/stores/cart.ts'

test('auto stock survives cart insertion, reload and snapshot refresh', (t) => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
  let saved: string | null = null
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: () => saved,
      setItem: (_key: string, value: string) => { saved = value },
    },
  })
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous)
    else Reflect.deleteProperty(globalThis, 'localStorage')
  })

  const cart = useCartStore(createPinia())
  cart.addItem({
    productId: 1, skuId: 2, slug: 'test', title: {}, priceAmount: '1.00', quantity: 1,
    fulfillmentType: 'auto', skuAutoStockAvailable: -1, maxPurchaseQuantity: 3,
  })
  assert.equal(cart.items[0]?.skuAutoStockAvailable, -1)

  const restored = useCartStore(createPinia())
  assert.equal(restored.items[0]?.skuAutoStockAvailable, -1)
  for (const stock of [0, 5, -1]) {
    restored.patchItem(1, 2, { skuAutoStockAvailable: stock })
    assert.equal(restored.items[0]?.skuAutoStockAvailable, stock)
    assert.equal(restored.items[0]?.maxPurchaseQuantity, 3)
  }
})
