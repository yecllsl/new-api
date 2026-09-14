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
import { describe, expect, test } from 'vitest'

import type { Channel } from '../../types'
import {
  buildSettingJSON,
  normalizeUpstreamCostMarkup,
  transformChannelToFormDefaults,
  UPSTREAM_COST_MARKUP_DEFAULT,
} from '../channel-form'

// Only the fields the transform reads are provided; the rest of the API shape
// is irrelevant for setting-JSON round-trips.
function channelWithSetting(setting: string): Channel {
  return { setting, channel_info: {}, type: 1 } as unknown as Channel
}

describe('upstream cost billing channel settings', () => {
  test('reads the switch and markup from the stored setting JSON', () => {
    const form = transformChannelToFormDefaults(
      channelWithSetting(
        '{"upstream_cost_billing":true,"upstream_cost_markup":1.1}'
      )
    )
    expect(form.upstream_cost_billing).toBe(true)
    expect(form.upstream_cost_markup).toBe(1.1)
  })

  test('defaults to ratio billing when the stored setting JSON has no such fields', () => {
    const form = transformChannelToFormDefaults(channelWithSetting('{}'))
    expect(form.upstream_cost_billing).toBe(false)
    expect(form.upstream_cost_markup).toBe(UPSTREAM_COST_MARKUP_DEFAULT)
  })

  test('round-trips the switch and a non-default markup through buildSettingJSON', () => {
    const form = transformChannelToFormDefaults(
      channelWithSetting(
        '{"upstream_cost_billing":true,"upstream_cost_markup":1.1}'
      )
    )
    const setting = JSON.parse(buildSettingJSON(form))
    expect(setting.upstream_cost_billing).toBe(true)
    expect(setting.upstream_cost_markup).toBe(1.1)
  })

  test('omits both fields while the switch is off so a UI save cannot leave a stale flag', () => {
    const form = transformChannelToFormDefaults(
      channelWithSetting(
        '{"upstream_cost_billing":true,"upstream_cost_markup":1.1}'
      )
    )
    const setting = JSON.parse(
      buildSettingJSON({ ...form, upstream_cost_billing: false })
    )
    expect(setting).not.toHaveProperty('upstream_cost_billing')
    expect(setting).not.toHaveProperty('upstream_cost_markup')
  })

  test('keeps the flag while the markup stays at the neutral default', () => {
    const form = transformChannelToFormDefaults(
      channelWithSetting('{"upstream_cost_billing":true}')
    )
    const setting = JSON.parse(buildSettingJSON(form))
    expect(setting.upstream_cost_billing).toBe(true)
    expect(setting).not.toHaveProperty('upstream_cost_markup')
  })

  test('normalizes a zero or negative markup to the neutral default', () => {
    expect(normalizeUpstreamCostMarkup(0)).toBe(UPSTREAM_COST_MARKUP_DEFAULT)
    expect(normalizeUpstreamCostMarkup(-2)).toBe(UPSTREAM_COST_MARKUP_DEFAULT)
    expect(normalizeUpstreamCostMarkup(1.5)).toBe(1.5)
  })
})
