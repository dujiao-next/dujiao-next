/**
 * 分销子站与主站的能力差异。
 *
 * 分销子站订单走子站定价与差价利润，不参与主站推广返利（后端会在下单时清空 AFF 归因），
 * 因此子站不展示推广入口，也不生成推广链接。
 */

/** 当前站点是否提供推广返利能力。 */
export const isAffiliateAvailableOnSite = (isResellerTenant: boolean): boolean => !isResellerTenant

/** 按站点能力过滤个人中心侧栏入口。 */
export function filterVisiblePersonalSections<T extends { key: string }>(
  items: T[],
  options: { isResellerTenant: boolean; canAccessResellerConsole: boolean },
): T[] {
  return items.filter((item) => {
    if (item.key === 'reseller') return options.canAccessResellerConsole
    if (item.key === 'affiliate') return isAffiliateAvailableOnSite(options.isResellerTenant)
    return true
  })
}
