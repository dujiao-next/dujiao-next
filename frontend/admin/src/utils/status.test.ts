import { describe, expect, it } from 'vitest'
import { extractPaymentIPCheck, paymentExceptionLabel, paymentIPCheckReasonLabel } from './status'

const fakeT = (key: string) => `t:${key}`

describe('status payment exception & IP check helpers', () => {
  it('translates known exception code and falls back for unknown', () => {
    expect(paymentExceptionLabel(fakeT, 'payer_ip_mismatch_payment_succeeded')).toBe(
      't:admin.payments.exceptions.payer_ip_mismatch_payment_succeeded'
    )
    expect(paymentExceptionLabel((k) => k, 'custom_code')).toBe('custom_code')
    expect(paymentExceptionLabel(fakeT, '')).toBe('-')
  })

  it('extracts payer_ip_check safely from provider_payload', () => {
    expect(extractPaymentIPCheck(null)).toBeNull()
    expect(extractPaymentIPCheck({})).toBeNull()
    expect(extractPaymentIPCheck({ payer_ip_check: { checked: false } })).toBeNull()

    const info = extractPaymentIPCheck({
      payer_ip_check: {
        checked: true,
        matched: false,
        reason_code: 'ip_mismatch',
        reason: '支付 IP 与下单 IP 不一致',
        order_ip: '203.0.113.10',
        payer_ip: '198.51.100.99',
        checked_at: '2026-11-30T05:00:00Z',
      },
    })
    expect(info).toEqual({
      checked: true,
      matched: false,
      reasonCode: 'ip_mismatch',
      reason: '支付 IP 与下单 IP 不一致',
      orderIP: '203.0.113.10',
      payerIP: '198.51.100.99',
      checkedAt: '2026-11-30T05:00:00Z',
    })

    // 脱敏后的后台 payment 响应：provider_payload 为空，仅顶层返回 payer_ip_check
    const fromRedactedPayment = extractPaymentIPCheck({
      id: 99,
      exception_code: 'payer_ip_mismatch_payment_succeeded',
      payer_ip_check: {
        checked: true,
        matched: false,
        reason_code: 'ip_mismatch',
        reason: '支付 IP 与下单 IP 不一致',
        order_ip: '203.0.113.10',
        payer_ip: '198.51.100.99',
      },
    })
    expect(fromRedactedPayment?.orderIP).toBe('203.0.113.10')
    expect(fromRedactedPayment?.payerIP).toBe('198.51.100.99')
    expect(fromRedactedPayment?.reasonCode).toBe('ip_mismatch')
  })

  it('resolves IP check reason label from i18n or fallback reason text', () => {
    const info = extractPaymentIPCheck({
      payer_ip_check: {
        checked: true,
        matched: false,
        reason_code: 'payer_ip_missing',
        reason: 'fallback text',
        order_ip: '203.0.113.10',
        payer_ip: '',
      },
    })
    expect(paymentIPCheckReasonLabel(fakeT, info)).toBe('t:admin.payments.ipCheckReasons.payer_ip_missing')
    expect(paymentIPCheckReasonLabel((k) => k, info)).toBe('fallback text')
    expect(
      paymentIPCheckReasonLabel(fakeT, {
        checked: true,
        matched: true,
        reasonCode: '',
        reason: '',
        orderIP: '1.1.1.1',
        payerIP: '1.1.1.1',
        checkedAt: '',
      })
    ).toBe('')
  })
})
