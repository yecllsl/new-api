/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { Wallet } from '../index'
import {
  calculateAmount,
  extractPaymentErrorMessage,
  isApiSuccess,
  requestPayment,
} from '../api'
import { usePayment } from '../hooks/use-payment'
import {
  PENDING_ORDER_TTL_SECONDS,
  getRecordStatusConfig,
  isPendingOrderExpired,
} from '../lib/billing'

const i18n = createInstance()
const clients: QueryClient[] = []

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
  useAuthStore.getState().auth.setBundle({
    access_token: 'token',
    token_type: 'Bearer',
    access_expires_at: 1_900_000_000,
    user: { id: 1, username: 'alice', role: 1, quota: 5_000_000 },
    session: {
      sid: 'sid-1',
      current: true,
      login_method: 'password',
      ip: '127.0.0.1',
      user_agent: 'vitest',
      created_at: 1,
      last_active_at: 1,
      expires_at: 1_900_000_000,
    },
  })
})

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset('idle')
  window.history.replaceState({}, '', '/')
})

describe('wallet API message/data/url contract', () => {
  test('treats HTTP 200 {message: "success"|"error", data, url} without success boolean accurately', async () => {
    expect(
      isApiSuccess({ message: 'success', data: '10', url: '/zpay/api/pay/submit' } as never)
    ).toBe(true)
    expect(
      isApiSuccess({ message: 'error', data: 'invalid amount' } as never)
    ).toBe(false)
    expect(isApiSuccess({ success: false, message: 'success' })).toBe(false)
    expect(
      extractPaymentErrorMessage({
        message: 'error',
        data: '最小充值金额为 1',
      })
    ).toBe('最小充值金额为 1')

    vi.spyOn(api, 'post').mockImplementation(async (url) => {
      if (url === '/api/user/amount') {
        return { data: { message: 'success', data: '10.00' } }
      }
      if (url === '/api/user/pay') {
        return {
          data: {
            message: 'success',
            data: { pid: '1001', money: '10.00', type: 'alipay' },
            url: '/zpay/api/pay/submit',
          },
        }
      }
      throw new Error(`Unexpected POST ${url}`)
    })

    const amountRes = await calculateAmount({ amount: 10 })
    expect(isApiSuccess(amountRes)).toBe(true)
    expect(amountRes.data).toBe('10.00')

    const payRes = await requestPayment({ amount: 10, payment_method: 'alipay' })
    expect(isApiSuccess(payRes)).toBe(true)
    expect(payRes.url).toBe('/zpay/api/pay/submit')
    expect(payRes.data).toMatchObject({ pid: '1001', type: 'alipay' })
  })

  test('submits POST form to url with data on success and surfaces backend error data on failure', async () => {
    const submitSpy = vi
      .spyOn(HTMLFormElement.prototype, 'submit')
      .mockImplementation(() => {})
    const toastError = vi.spyOn(toast, 'error').mockImplementation(() => '')
    const toastSuccess = vi.spyOn(toast, 'success').mockImplementation(() => '')

    vi.spyOn(api, 'post').mockResolvedValueOnce({
      data: {
        message: 'success',
        data: { out_trade_no: 'USR1NO123', money: '10.00', type: 'alipay' },
        url: '/zpay/api/pay/submit',
      },
    })

    const { result } = renderHook(() => usePayment())
    let ok = false
    await act(async () => {
      ok = await result.current.processPayment(10, 'alipay')
    })

    expect(ok).toBe(true)
    expect(submitSpy).toHaveBeenCalledTimes(1)
    const submittedForm = submitSpy.mock.contexts[0] as HTMLFormElement
    expect(submittedForm.method.toUpperCase()).toBe('POST')
    expect(submittedForm.action).toContain('/zpay/api/pay/submit')
    expect(toastSuccess).toHaveBeenCalled()

    vi.spyOn(api, 'post').mockResolvedValueOnce({
      data: {
        message: 'error',
        data: '不支持的充值档位',
      },
    })
    await act(async () => {
      ok = await result.current.processPayment(99, 'alipay')
    })
    expect(ok).toBe(false)
    expect(toastError).toHaveBeenCalledWith('不支持的充值档位')
  })
})

describe('billing order expiration (>24h pending)', () => {
  test('marks pending orders older than 24h as Unpaid / Expired', () => {
    const now = 1_700_000_000
    expect(
      isPendingOrderExpired(
        { status: 'pending', create_time: now - PENDING_ORDER_TTL_SECONDS },
        now
      )
    ).toBe(false)
    expect(
      isPendingOrderExpired(
        {
          status: 'pending',
          create_time: now - PENDING_ORDER_TTL_SECONDS - 1,
        },
        now
      )
    ).toBe(true)
    expect(
      getRecordStatusConfig(
        {
          status: 'pending',
          create_time: now - PENDING_ORDER_TTL_SECONDS - 10,
        },
        now
      )
    ).toEqual({
      variant: 'danger',
      label: 'Unpaid / Expired',
    })
    expect(
      getRecordStatusConfig(
        {
          status: 'success',
          create_time: now - PENDING_ORDER_TTL_SECONDS - 1000,
        },
        now
      )
    ).toEqual({
      variant: 'success',
      label: 'Success',
    })
  })
})

describe('Wallet fixed tiers, Alipay-only presentation, and server-side polling', () => {
  test('renders fixed tiers without custom input, shows Alipay only with ¥/积分, and polls topup/self ignoring return_url query params', async () => {
    window.history.replaceState(
      {},
      '',
      '/wallet?trade_status=TRADE_SUCCESS&money=999&out_trade_no=FAKE'
    )

    let topupSelfPollCount = 0
    let currentQuota = 5_000_000
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/status') {
        return { data: { success: true, data: { price: 1 } } }
      }
      if (url === '/api/user/self') {
        return {
          data: {
            success: true,
            data: {
              id: 1,
              username: 'alice',
              quota: currentQuota,
              used_quota: 0,
              request_count: 0,
              aff_quota: 0,
              aff_history_quota: 0,
              aff_count: 0,
              group: 'default',
            },
          },
        }
      }
      if (url === '/api/user/topup/info') {
        return {
          data: {
            success: true,
            data: {
              enable_online_topup: true,
              enable_stripe_topup: true,
              pay_methods: [
                { name: '支付宝', type: 'alipay' },
                { name: '微信支付', type: 'wxpay' },
                { name: 'Stripe', type: 'stripe' },
              ],
              min_topup: 1,
              stripe_min_topup: 5,
              amount_options: [10, 50, 100],
              discount: {},
              enable_redemption: false,
            },
          },
        }
      }
      if (url === '/api/user/aff') {
        return { data: { success: true, data: 'AFF123' } }
      }
      if (url.startsWith('/api/subscription/')) {
        return { data: { success: true, data: [] } }
      }
      if (url.startsWith('/api/user/topup/self')) {
        topupSelfPollCount += 1
        return {
          data: {
            success: true,
            data: {
              total: 1,
              items: [
                {
                  id: 101,
                  user_id: 1,
                  amount: 10,
                  money: 10,
                  trade_no: 'USR1NO101',
                  payment_method: 'alipay',
                  create_time: Math.floor(Date.now() / 1000),
                  status: topupSelfPollCount >= 2 ? 'success' : 'pending',
                },
              ],
            },
          },
        }
      }
      return { data: { success: true, data: {} } }
    })

    vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
      if (url === '/api/user/amount') {
        const req = body as { amount: number }
        return { data: { message: 'success', data: String(req.amount) } }
      }
      throw new Error(`Unexpected POST ${url}`)
    })

    const toastSuccess = vi.spyOn(toast, 'success').mockImplementation(() => '')
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    clients.push(client)

    render(
      <QueryClientProvider client={client}>
        <I18nextProvider i18n={i18n}>
          <Wallet />
        </I18nextProvider>
      </QueryClientProvider>
    )

    // Fixed tiers appear; custom number input does not exist
    await screen.findByRole('button', { name: /10 积分/ })
    expect(screen.queryByRole('spinbutton')).not.toBeInTheDocument()

    // Alipay only: wxpay and stripe are hidden
    expect(screen.getByRole('button', { name: '支付宝' })).toBeVisible()
    expect(screen.queryByRole('button', { name: '微信支付' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Stripe' })).not.toBeInTheDocument()

    // Summary displays ¥XX.XX / XX 积分 and zero $
    expect(
      await screen.findByTestId('wallet-payable-summary')
    ).toHaveTextContent('¥10.00 / 10 积分')
    expect(document.body.textContent).not.toContain('$')

    // Return-url query params alone NEVER credit or trigger success toast
    expect(toastSuccess).not.toHaveBeenCalledWith('支付成功，余额已更新')

    // Returning to window triggers server-side /api/user/topup/self check and updates balance
    currentQuota = 10_000_000
    await act(async () => {
      fireEvent(window, new Event('focus'))
    })

    await waitFor(() => {
      expect(topupSelfPollCount).toBeGreaterThanOrEqual(2)
      expect(toastSuccess).toHaveBeenCalledWith('支付成功，余额已更新')
    })
  })
})
