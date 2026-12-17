import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { useAdminBrandStore } from './adminBrand'

describe('admin brand', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('preserves the default collapsed label for old and cleared settings', () => {
    const brand = useAdminBrandStore()
    for (const value of [undefined, null, 123, '   ']) {
      brand.setName('Demo')
      brand.setName(value)
      expect(brand.name).toBe('')
      expect(brand.shortName).toBe('D&J')
    }
  })

  it('trims names and derives the compact label without splitting surrogate pairs', () => {
    const brand = useAdminBrandStore()
    brand.setName('  示例商城  ')
    expect(brand.name).toBe('示例商城')
    expect(brand.shortName).toBe('示例')
    brand.setName('A🚀 Store')
    expect(brand.shortName).toBe('A🚀')
  })
})
