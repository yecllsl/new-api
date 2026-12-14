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
import { afterEach, describe, expect, test } from 'vitest'

import {
  formatBillingCreditsFromUSD,
  formatCredits,
  formatLogQuota,
  formatQuota,
  getCreditLabel,
  parseQuotaFromDollars,
  quotaUnitsToDollars,
} from '@/lib/format'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

afterEach(() => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

describe('credit formatting (quota / 500_000 -> 积分)', () => {
  test.each([
    { quotaDisplayType: 'USD' as const, symbol: '$' },
    { quotaDisplayType: 'CUSTOM' as const, symbol: '¤' },
    { quotaDisplayType: 'CUSTOM' as const, symbol: '积分' },
  ])(
    'formats balances in 2 decimals and usage-logs in 4 decimals under $quotaDisplayType ($symbol)',
    ({ quotaDisplayType, symbol }) => {
      useSystemConfigStore.getState().setConfig({
        currency: {
          ...DEFAULT_CURRENCY_CONFIG,
          quotaDisplayType,
          customCurrencySymbol: symbol,
          customCurrencyExchangeRate: 1,
        },
      })

      expect(getCreditLabel()).toBe('积分')
      expect(formatCredits(5_000_000)).toBe('10.00 积分')
      expect(formatQuota(5_000_000)).toBe('10.00 积分')
      expect(formatQuota(0)).toBe('0.00 积分')

      // Small single-call costs keep 4 decimal places so they never round to 0.00 积分
      expect(formatLogQuota(600)).toBe('0.0012 积分')
      expect(formatLogQuota(5_000)).toBe('0.0100 积分')
      expect(formatLogQuota(0)).toBe('0.0000 积分')
      expect(formatLogQuota(1)).toBe('0.000002 积分')

      // Bidirectional 500,000 quota <-> 1 credit conversion
      expect(parseQuotaFromDollars(10)).toBe(5_000_000)
      expect(quotaUnitsToDollars(5_000_000)).toBe(10)
      expect(parseQuotaFromDollars(0.25)).toBe(125_000)
      expect(quotaUnitsToDollars(125_000)).toBe(0.25)

      // Model pricing credit formatting leaves zero $
      expect(formatBillingCreditsFromUSD(2)).toBe('2 积分')
      expect(formatBillingCreditsFromUSD(0.25)).toBe('0.25 积分')
      expect(formatBillingCreditsFromUSD(2, { showSymbol: false })).toBe('2')
    }
  )
})
