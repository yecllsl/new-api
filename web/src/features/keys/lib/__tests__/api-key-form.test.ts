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
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import {
  API_KEY_FORM_DEFAULT_VALUES,
  transformApiKeyToFormDefaults,
  transformFormDataToPayload,
} from '../api-key-form'
import type { ApiKey } from '../../types'

afterEach(() => {
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

describe('api-key-form bidirectional credits * 500_000 conversion', () => {
  test('converts form credits to 500,000-unit quota and back cleanly', () => {
    useSystemConfigStore.getState().setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
    })

    const payload = transformFormDataToPayload({
      ...API_KEY_FORM_DEFAULT_VALUES,
      name: 'credits-key',
      unlimited_quota: false,
      remain_quota_dollars: 12.5,
    })
    expect(payload.remain_quota).toBe(6_250_000)

    const apiKey: ApiKey = {
      id: 1,
      key: 'sk-test',
      status: 1,
      name: 'credits-key',
      remain_quota: 6_250_000,
      unlimited_quota: false,
      used_quota: 0,
      created_time: 1,
      accessed_time: 1,
      expired_time: -1,
      model_limits_enabled: false,
      model_limits: '',
      allow_ips: '',
      allow_user_quota_query: true,
      group: 'default',
      auto_groups: [],
      cross_group_retry: false,
    }
    const roundTrip = transformApiKeyToFormDefaults(apiKey)
    expect(roundTrip.remain_quota_dollars).toBe(12.5)
  })
})
