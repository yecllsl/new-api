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
import { describe, expect, test, vi } from 'vitest'

import { CHANNEL_TYPE_NEW_API, CHANNEL_TYPE_TASK_PLUGIN } from '../../constants'
import { channelSchema } from '../../types'
import {
  buildSettingJSON,
  CHANNEL_FORM_DEFAULT_VALUES,
  HTTP_PROTOCOL_AUTO,
  HTTP_PROTOCOL_HTTP1,
  transformChannelToFormDefaults,
  transformFormDataToUpdatePayload,
} from '../channel-form'

describe('channel.setting unknown key preservation', () => {
  test('preserves unknown backend-managed keys across edit-and-save roundtrip', () => {
    const channel = channelSchema.parse({
      id: 101,
      name: 'Managed channel',
      type: 1,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      models: 'gpt-4o',
      group: 'default',
      base_url: 'https://upstream.example',
      setting: JSON.stringify({
        managed_by: 'gateway-sync',
        managed_version: 1,
        upstream_cost_billing: true,
        upstream_cost_markup: 1.1,
        custom_meta: { region: 'us-east' },
        force_format: false,
      }),
    })

    const formValues = transformChannelToFormDefaults(channel)
    expect(formValues.force_format).toBe(false)

    const updatedForm = {
      ...formValues,
      force_format: true,
      proxy: 'http://127.0.0.1:8080',
    }

    const builtSetting = JSON.parse(buildSettingJSON(updatedForm))
    expect(builtSetting).toMatchObject({
      managed_by: 'gateway-sync',
      managed_version: 1,
      upstream_cost_billing: true,
      upstream_cost_markup: 1.1,
      custom_meta: { region: 'us-east' },
      force_format: true,
      proxy: 'http://127.0.0.1:8080',
    })

    const updatePayload = transformFormDataToUpdatePayload(
      updatedForm,
      channel.id
    )
    const savedSetting = JSON.parse(updatePayload.setting ?? '{}')
    expect(savedSetting).toMatchObject({
      managed_by: 'gateway-sync',
      managed_version: 1,
      upstream_cost_billing: true,
      upstream_cost_markup: 1.1,
      custom_meta: { region: 'us-east' },
      force_format: true,
      proxy: 'http://127.0.0.1:8080',
    })
  })

  test('deletes unset or disabled form-managed keys while keeping unknown keys', () => {
    const channel = channelSchema.parse({
      id: 102,
      name: 'Managed channel with optional flags',
      type: 1,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      models: 'gpt-4o',
      group: 'default',
      base_url: 'https://upstream.example',
      setting: JSON.stringify({
        managed_by: 'gateway-sync',
        managed_version: 2,
        upstream_cost_billing: true,
        upstream_cost_markup: 1.25,
        task_plugin_key: 'stale-plugin',
        task_extend_plugin_keys: ['ext-a'],
        request_plugins: ['req-a'],
        tls_insecure_skip_verify: true,
        http_protocol: HTTP_PROTOCOL_HTTP1,
        http2_connection_shards: 4,
      }),
    })

    const formValues = transformChannelToFormDefaults(channel)
    const savedSetting = JSON.parse(
      buildSettingJSON({
        ...formValues,
        request_plugins: [],
        tls_insecure_skip_verify: false,
        http_protocol: HTTP_PROTOCOL_AUTO,
        http2_connection_shards: 1,
      })
    )

    expect(savedSetting).toMatchObject({
      managed_by: 'gateway-sync',
      managed_version: 2,
      upstream_cost_billing: true,
      upstream_cost_markup: 1.25,
    })
    expect(savedSetting).not.toHaveProperty('task_plugin_key')
    expect(savedSetting).not.toHaveProperty('task_extend_plugin_keys')
    expect(savedSetting).not.toHaveProperty('request_plugins')
    expect(savedSetting).not.toHaveProperty('tls_insecure_skip_verify')
    expect(savedSetting).not.toHaveProperty('http_protocol')
    expect(savedSetting).not.toHaveProperty('http2_connection_shards')
  })

  test('retains unknown keys when editing HTTP/2 shards or switching channel types', () => {
    const channel = channelSchema.parse({
      id: 103,
      name: 'Plugin to New API channel',
      type: CHANNEL_TYPE_TASK_PLUGIN,
      key: '',
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
      models: 'model-a',
      group: 'default',
      base_url: 'https://upstream.example',
      setting: JSON.stringify({
        managed_by: 'gateway-sync',
        task_plugin_key: 'plugin-a',
        http2_connection_shards: 3,
      }),
    })

    const formValues = transformChannelToFormDefaults(channel)
    const savedSetting = JSON.parse(
      buildSettingJSON({
        ...formValues,
        type: CHANNEL_TYPE_NEW_API,
        task_extend_plugin_keys: ['plugin-b'],
        http_protocol: HTTP_PROTOCOL_HTTP1,
      })
    )

    expect(savedSetting).toMatchObject({
      managed_by: 'gateway-sync',
      task_extend_plugin_keys: ['plugin-b'],
      http_protocol: HTTP_PROTOCOL_HTTP1,
    })
    expect(savedSetting).not.toHaveProperty('task_plugin_key')
    expect(savedSetting).not.toHaveProperty('http2_connection_shards')
  })

  test.each(['', '   ', 'null', '[]', '123', '"text"', '{invalid-json'])(
    'safely ignores non-object or invalid JSON setting: %j',
    (rawSetting) => {
      const consoleErrorSpy = vi
        .spyOn(console, 'error')
        .mockImplementation(() => undefined)
      try {
        const result = JSON.parse(
          buildSettingJSON({
            ...CHANNEL_FORM_DEFAULT_VALUES,
            setting: rawSetting,
            force_format: true,
          })
        )
        expect(result).toMatchObject({
          force_format: true,
          thinking_to_content: false,
          proxy: '',
          pass_through_body_enabled: false,
          responses_websocket_enabled: false,
          system_prompt: '',
          system_prompt_override: false,
        })
      } finally {
        consoleErrorSpy.mockRestore()
      }
    }
  )
})
