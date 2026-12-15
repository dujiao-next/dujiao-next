import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/stores/auth', () => ({
  useAdminAuthStore: () => ({ token: '' }),
}))

const TOKEN_KEY = 'admin_token'

// session.ts 持有模块级的单飞状态，每个用例重新加载以隔离。
async function loadSession() {
  vi.resetModules()
  return import('./session')
}

const jsonResponse = (body: unknown) => ({ ok: true, json: async () => body })

beforeEach(() => {
  localStorage.clear()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

const makeToken = (expiresAtMs: number) => {
  const payload = btoa(JSON.stringify({ exp: Math.floor(expiresAtMs / 1000) }))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '')
  return `header.${payload}.signature`
}

describe('recoverSession', () => {
  it('续期成功时写入并返回新 token', async () => {
    localStorage.setItem(TOKEN_KEY, 'old-token')
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ status_code: 0, data: { token: 'new-token' } }))
    vi.stubGlobal('fetch', fetchMock)

    const { recoverSession } = await loadSession()

    await expect(recoverSession()).resolves.toBe('new-token')
    expect(localStorage.getItem(TOKEN_KEY)).toBe('new-token')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    const firstCall = fetchMock.mock.calls[0]
    expect(String(firstCall?.[0])).toContain('/admin/auth/refresh')
  })

  it('续期失败时回落到原地重新登录', async () => {
    localStorage.setItem(TOKEN_KEY, 'expired-token')
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, json: async () => ({}) }))

    const { recoverSession, registerReloginHandler } = await loadSession()
    registerReloginHandler(async () => {
      localStorage.setItem(TOKEN_KEY, 'relogged-token')
      return true
    })

    await expect(recoverSession()).resolves.toBe('relogged-token')
  })

  it('用户放弃登录时返回 null 且不篡改现有 token', async () => {
    localStorage.setItem(TOKEN_KEY, 'expired-token')
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, json: async () => ({}) }))

    const { recoverSession, registerReloginHandler } = await loadSession()
    registerReloginHandler(async () => false)

    await expect(recoverSession()).resolves.toBeNull()
    expect(localStorage.getItem(TOKEN_KEY)).toBe('expired-token')
  })

  it('body 里 status_code=401 也视为续期失败', async () => {
    localStorage.setItem(TOKEN_KEY, 'expired-token')
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue(jsonResponse({ status_code: 401, msg: 'session expired' })),
    )

    const { recoverSession, registerReloginHandler } = await loadSession()
    const handler = vi.fn(async () => false)
    registerReloginHandler(handler)

    await expect(recoverSession()).resolves.toBeNull()
    expect(handler).toHaveBeenCalledTimes(1)
  })

  it('没有 token 时不发续期请求', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    const { recoverSession, registerReloginHandler } = await loadSession()
    registerReloginHandler(async () => false)

    await expect(recoverSession()).resolves.toBeNull()
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('并发调用共享同一次续期（单飞）', async () => {
    localStorage.setItem(TOKEN_KEY, 'old-token')
    const fetchMock = vi
      .fn()
      .mockResolvedValue(jsonResponse({ status_code: 0, data: { token: 'new-token' } }))
    vi.stubGlobal('fetch', fetchMock)

    const { recoverSession } = await loadSession()

    const first = recoverSession()
    const second = recoverSession()
    expect(second).toBe(first)

    await expect(first).resolves.toBe('new-token')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('续期请求抛异常时回落到重新登录', async () => {
    localStorage.setItem(TOKEN_KEY, 'old-token')
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('network down')))

    const { recoverSession, registerReloginHandler } = await loadSession()
    registerReloginHandler(async () => {
      localStorage.setItem(TOKEN_KEY, 'relogged-token')
      return true
    })

    await expect(recoverSession()).resolves.toBe('relogged-token')
  })
})

describe('会话保活', () => {
  afterEach(() => {
    vi.useRealTimers()
  })

  const okRefresh = () =>
    vi.fn().mockResolvedValue(
      jsonResponse({
        status_code: 0,
        data: { token: makeToken(Date.now() + 24 * 60 * 60 * 1000) },
      }),
    )

  it('剩余有效期不足提前量时立即静默续期', async () => {
    vi.useFakeTimers()
    // 刚刷新页面 / 新开标签页，token 只剩 1 分钟：不能直接放弃调度。
    localStorage.setItem(TOKEN_KEY, makeToken(Date.now() + 60 * 1000))
    const fetchMock = okRefresh()
    vi.stubGlobal('fetch', fetchMock)

    const { scheduleSessionKeepAlive } = await loadSession()
    scheduleSessionKeepAlive()
    await vi.advanceTimersByTimeAsync(0)

    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('静默续期失败时不弹出重新登录框', async () => {
    vi.useFakeTimers()
    localStorage.setItem(TOKEN_KEY, makeToken(Date.now() + 60 * 1000))
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, json: async () => ({}) }))

    const { scheduleSessionKeepAlive, registerReloginHandler } = await loadSession()
    const handler = vi.fn(async () => true)
    registerReloginHandler(handler)

    scheduleSessionKeepAlive()
    await vi.advanceTimersByTimeAsync(0)

    expect(handler).not.toHaveBeenCalled()
  })

  it('token 已过期时不调度续期（交给业务请求 401）', async () => {
    vi.useFakeTimers()
    localStorage.setItem(TOKEN_KEY, makeToken(Date.now() - 1000))
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    const { scheduleSessionKeepAlive } = await loadSession()
    scheduleSessionKeepAlive()
    await vi.advanceTimersByTimeAsync(60 * 1000)

    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('到期前提前量以内不提前续期', async () => {
    vi.useFakeTimers()
    localStorage.setItem(TOKEN_KEY, makeToken(Date.now() + 30 * 60 * 1000))
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)

    const { scheduleSessionKeepAlive } = await loadSession()
    scheduleSessionKeepAlive()
    await vi.advanceTimersByTimeAsync(60 * 1000)

    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('cancelSessionKeepAlive 停掉待触发的定时续期', async () => {
    vi.useFakeTimers()
    localStorage.setItem(TOKEN_KEY, makeToken(Date.now() + 30 * 60 * 1000))
    const fetchMock = okRefresh()
    vi.stubGlobal('fetch', fetchMock)

    const { scheduleSessionKeepAlive, cancelSessionKeepAlive } = await loadSession()
    scheduleSessionKeepAlive()
    cancelSessionKeepAlive()
    await vi.advanceTimersByTimeAsync(30 * 60 * 1000)

    expect(fetchMock).not.toHaveBeenCalled()
  })
})
