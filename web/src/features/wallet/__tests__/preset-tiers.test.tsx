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
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { DEFAULT_PRESET_MULTIPLIERS } from '../constants'
import { Wallet } from '../index'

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
  vi.restoreAllMocks()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset('idle')
})

describe('Wallet 8 preset tiers single-row layout', () => {
  test('uses [2, 5, 10, 20, 50, 100, 1000, 5000] default preset multipliers', () => {
    expect(DEFAULT_PRESET_MULTIPLIERS).toEqual([
      2, 5, 10, 20, 50, 100, 1000, 5000,
    ])
  })

  test('renders 8 configured preset tiers without 1 积分 on md:grid-cols-8', async () => {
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
              quota: 0,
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
              pay_methods: [{ name: '支付宝', type: 'alipay' }],
              min_topup: 2,
              amount_options: [2, 5, 10, 20, 50, 100, 1000, 5000],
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
      return { data: { success: true, data: { total: 0, items: [] } } }
    })

    vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
      if (url === '/api/user/amount') {
        const req = body as { amount: number }
        return { data: { message: 'success', data: String(req.amount) } }
      }
      throw new Error(`Unexpected POST ${url}`)
    })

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

    const expectedLabels = [
      /^2 积分/,
      /^5 积分/,
      /^10 积分/,
      /^20 积分/,
      /^50 积分/,
      /^100 积分/,
      /^1,000 积分/,
      /^5,000 积分/,
    ]

    await screen.findByRole('button', { name: /^2 积分/ })
    const grid = screen.getByTestId('wallet-preset-grid')
    expect(grid).toHaveClass('md:grid-cols-8')
    for (const label of expectedLabels) {
      expect(screen.getByRole('button', { name: label })).toBeInTheDocument()
    }
    expect(
      screen.queryByRole('button', { name: /^1 积分/ })
    ).not.toBeInTheDocument()
    await waitFor(() => {
      expect(
        screen.getByTestId('wallet-payable-summary')
      ).toHaveTextContent('¥2.00 / 2 积分')
    })
  })
})
