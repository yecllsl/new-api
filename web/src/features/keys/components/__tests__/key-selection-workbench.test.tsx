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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { TooltipProvider } from '@/components/ui/tooltip'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { ApiKeys } from '../../index'
import { KEY_SELECTION_CAPABILITIES_STORAGE_KEY } from '../../lib/key-selection'
import type {
  ApiKey,
  KeySelectionCapabilities,
  RatePreviewRequest,
  RatePreviewResponse,
} from '../../types'
import { ApiKeyGroupCell } from '../api-key-group-cell'
import { ApiKeysMutateDrawer } from '../api-keys-mutate-drawer'
import { ApiKeysProvider } from '../api-keys-provider'

const CAPABILITIES_CALIBRATED: KeySelectionCapabilities = {
  groups: [
    { id: 'route-cost', label: '经济', mode: 'routed', status: 'open' },
    { id: 'route-cache', label: '长任务', mode: 'routed', status: 'open' },
    { id: 'route-fast', label: '极速', mode: 'routed', status: 'coming_soon' },
    { id: 'baidu', label: '百度直连', mode: 'direct', status: 'open' },
  ],
  tier_calibration_ready: true,
  tier_calibration_notice: '分类准确率待校准',
  default_markup: 1.1,
  sample_models: {
    'llm:gpt': 'gpt-5',
    'llm:claude': 'claude-sonnet-4-5',
    'llm:deepseek': 'deepseek-v4.1-flash-1017',
    'image:gpt': 'gpt-image-1',
  },
  official_prices_ready: true,
}

const CAPABILITIES_GATED: KeySelectionCapabilities = {
  ...CAPABILITIES_CALIBRATED,
  tier_calibration_ready: false,
}

const PREVIEW_AVAILABLE_WITH_PRICE: RatePreviewResponse = {
  status: 'available',
  estimated_rate: 0.22,
  jump_rate: 0.33,
  display_low: '0.22',
  display_high: '0.36',
  has_backup: true,
  clip_reasons: [],
  snapshot_version: 'v20261210_01',
  official_price_per_1m: { input_usd: 3.0, output_usd: 15.0 },
  direct_channel_preview: null,
}

const PREVIEW_MISSING_PRICE: RatePreviewResponse = {
  status: 'available',
  estimated_rate: 0.165,
  jump_rate: 0.165,
  display_low: '0.17',
  display_high: '0.18',
  has_backup: true,
  clip_reasons: [],
  snapshot_version: 'v20261210_01',
  official_price_per_1m: null,
  direct_channel_preview: null,
}

const PREVIEW_DEGRADED: RatePreviewResponse = {
  status: 'degraded',
  estimated_rate: 1.32,
  jump_rate: 1.32,
  display_low: '1.3',
  display_high: '1.5',
  has_backup: false,
  clip_reasons: [],
  snapshot_version: 'v20261210_01',
  official_price_per_1m: { input_usd: 3.0, output_usd: 15.0 },
  direct_channel_preview: null,
}

const PREVIEW_UNAVAILABLE_CLIPPED: RatePreviewResponse = {
  status: 'unavailable',
  estimated_rate: null,
  jump_rate: null,
  display_low: null,
  display_high: null,
  has_backup: false,
  clip_reasons: [
    'clipped_by_max_rate',
    'clipped_by_tier',
    'clipped_by_quality_gate',
    'clipped_by_pool_cap',
  ],
  snapshot_version: 'v20261210_01',
  official_price_per_1m: { input_usd: 3.0, output_usd: 15.0 },
  direct_channel_preview: null,
}

const PREVIEW_DIRECT_BAIDU: RatePreviewResponse = {
  status: 'available',
  estimated_rate: 0.5,
  jump_rate: 0.5,
  display_low: '0.50',
  display_high: '0.50',
  has_backup: false,
  clip_reasons: [],
  snapshot_version: 'direct:1766316000',
  official_price_per_1m: { input_usd: 0.56, output_usd: 1.68 },
  direct_channel_preview: {
    group: 'baidu',
    mode: 'direct',
    pricing_source: 'newapi_manual',
    quota_type: 0,
    input_usd_per_1m: 0.28,
    output_usd_per_1m: 0.42,
    per_request_usd: null,
    equivalent_rate: 0.5,
    models: ['deepseek-v4.1-flash-1017', 'kimi-k3.1-pro'],
  },
}

type ApiMethod = (url: string, data?: unknown) => Promise<{ data: unknown }>

const apiClient = api as unknown as {
  get: ApiMethod
  post: ApiMethod
  put: ApiMethod
}
const originalGet = apiClient.get
const originalPost = apiClient.post
const originalPut = apiClient.put
const clients: QueryClient[] = []

async function createTestI18n(lng: 'en' | 'zhCN' = 'zhCN') {
  const i18n = createInstance()
  await i18n.use(initReactI18next).init({
    lng,
    resources: {
      en: { translation: {} },
      zhCN: { translation: zh.translation },
    },
  })
  return i18n
}

interface MockFixtureOptions {
  capabilities?: KeySelectionCapabilities | null
  capabilitiesPromise?: Promise<{ data: unknown }>
  previewHandler?: (payload: RatePreviewRequest) => RatePreviewResponse
  tokenDetail?: ApiKey
}

function setupWorkbenchMocks(options: MockFixtureOptions = {}) {
  const getCalls: string[] = []
  const previewCalls: RatePreviewRequest[] = []
  const createdPayloads: Array<Record<string, unknown>> = []
  const updatedPayloads: Array<Record<string, unknown>> = []

  apiClient.get = async (url) => {
    getCalls.push(url)
    if (url === '/api/zz/capabilities') {
      if (options.capabilitiesPromise) {
        return options.capabilitiesPromise
      }
      if (options.capabilities === null) {
        throw new Error('404 Not Found')
      }
      return { data: options.capabilities ?? CAPABILITIES_CALIBRATED }
    }
    if (url === '/api/status') {
      return { data: { data: { default_use_auto_group: false } } }
    }
    if (url === '/api/user/models') {
      return {
        data: {
          success: true,
          data: ['gpt-5', 'claude-sonnet-4-5', 'deepseek-v4.1-flash-1017'],
        },
      }
    }
    if (url === '/api/user/self/groups') {
      return {
        data: {
          success: true,
          data: {
            default: { desc: 'Standard access', ratio: 1 },
          },
        },
      }
    }
    if (url === '/api/token/auto-groups') {
      return {
        data: {
          success: true,
          data: { groups: ['default'], max_count: 5 },
        },
      }
    }
    if (url.startsWith('/api/token/?')) {
      return {
        data: {
          success: true,
          data: { items: [], total: 0, page: 1, page_size: 20 },
        },
      }
    }
    if (url.startsWith('/api/token/') && options.tokenDetail) {
      return { data: { success: true, data: options.tokenDetail } }
    }
    throw new Error(`Unexpected GET ${url}`)
  }

  apiClient.post = async (url, data) => {
    if (url === '/api/zz/rate-preview') {
      const payload = data as RatePreviewRequest
      previewCalls.push(payload)
      const response = options.previewHandler
        ? options.previewHandler(payload)
        : PREVIEW_AVAILABLE_WITH_PRICE
      return { data: response }
    }
    if (url === '/api/token/') {
      createdPayloads.push(data as Record<string, unknown>)
      return { data: { success: true, data: {} } }
    }
    throw new Error(`Unexpected POST ${url}`)
  }

  apiClient.put = async (url, data) => {
    if (url === '/api/token/') {
      updatedPayloads.push(data as Record<string, unknown>)
      return { data: { success: true, data: {} } }
    }
    throw new Error(`Unexpected PUT ${url}`)
  }

  return { getCalls, previewCalls, createdPayloads, updatedPayloads }
}

async function renderWorkbenchDrawer(params?: {
  lng?: 'en' | 'zhCN'
  currentRow?: ApiKey
}) {
  const i18n = await createTestI18n(params?.lng ?? 'zhCN')
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(queryClient)

  const onOpenChange = vi.fn()
  render(
    <QueryClientProvider client={queryClient}>
      <I18nextProvider i18n={i18n}>
        <TooltipProvider>
          <ApiKeysProvider>
            <ApiKeysMutateDrawer
              open
              onOpenChange={onOpenChange}
              currentRow={params?.currentRow}
            />
          </ApiKeysProvider>
        </TooltipProvider>
      </I18nextProvider>
    </QueryClientProvider>
  )

  return { i18n, queryClient, onOpenChange }
}

afterEach(() => {
  cleanup()
  localStorage.clear()
  apiClient.get = originalGet
  apiClient.post = originalPost
  apiClient.put = originalPut
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

describe('Key Selection Workbench', () => {
  test('falls back cleanly to native form when /api/zz/capabilities fails', async () => {
    setupWorkbenchMocks({ capabilities: null })
    await renderWorkbenchDrawer({ lng: 'en' })

    const submitBtn = await screen.findByRole('button', {
      name: 'Save changes',
    })
    await waitFor(() => expect(submitBtn).toBeEnabled())
    expect(
      screen.queryByTestId('key-selection-workbench')
    ).not.toBeInTheDocument()
    expect(screen.getByText('Group')).toBeInTheDocument()
    expect(submitBtn).not.toHaveClass('zz-workbench-primary-btn')
    expect(submitBtn.closest('.zz-workbench')).toBeNull()
  })

  test('scopes SheetFooter primary submit button inside .zz-workbench when workbench is enabled', async () => {
    setupWorkbenchMocks()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const submitBtn = screen.getByRole('button', {
      name: zh.translation['Create API Key'],
    })
    const sheetContent = submitBtn.closest('[data-slot="sheet-content"]')
    const sheetFooter = submitBtn.closest('[data-slot="sheet-footer"]')

    expect(sheetContent).not.toBeNull()
    expect(sheetFooter).not.toBeNull()
    expect(sheetContent).toHaveClass('zz-workbench')
    expect(submitBtn).toHaveClass('zz-workbench-primary-btn')
    expect(submitBtn.closest('.zz-workbench')).toBe(sheetContent)
  })

  test('renders 4 top entry cards, dynamic strategies, and never exposes route-priciest or static 1x badges', async () => {
    setupWorkbenchMocks()
    await renderWorkbenchDrawer()

    const workbench = await screen.findByTestId('key-selection-workbench')
    expect(screen.getByTestId('quick-card-codex')).toBeInTheDocument()
    expect(screen.getByTestId('quick-card-claude')).toBeInTheDocument()
    expect(screen.getByTestId('quick-card-dsh')).toBeInTheDocument()
    expect(screen.getByTestId('quick-card-expert')).toBeInTheDocument()

    expect(screen.getByTestId('strategy-group-route-cost')).toBeEnabled()
    expect(screen.getByTestId('strategy-group-quality')).toBeEnabled()
    await waitFor(() =>
      expect(screen.getByTestId('strategy-group-route-cache')).toBeEnabled()
    )
    expect(screen.getByTestId('strategy-group-route-fast')).toBeDisabled()
    expect(screen.getByTestId('strategy-group-route-fast')).toHaveTextContent(
      '即将开放'
    )
    expect(screen.getByTestId('strategy-group-baidu')).toBeEnabled()
    expect(
      screen.queryByRole('switch', { name: /quality_gate/ })
    ).not.toBeInTheDocument()

    expect(workbench.textContent).not.toContain('route-priciest')
    expect(workbench.textContent).not.toContain('quality"')
  })

  test('preset populates form and refreshes preview without submitting POST /api/token/; Expert clears preset selection', async () => {
    const { previewCalls, createdPayloads } = setupWorkbenchMocks()
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('quick-card-codex'))
    await user.click(screen.getByTestId('preset-option-codex-value'))

    expect(createdPayloads).toHaveLength(0)
    await waitFor(() =>
      expect(
        previewCalls.some(
          (call) =>
            call.group === 'route-cost' &&
            call.family === 'gpt' &&
            call.quality_gate === true
        )
      ).toBe(true)
    )
    expect(screen.getByTestId('quick-card-codex')).toHaveAttribute(
      'data-active',
      'true'
    )

    await user.click(screen.getByTestId('quick-card-expert'))
    expect(screen.getByTestId('quick-card-expert')).toHaveAttribute(
      'data-active',
      'true'
    )
    expect(screen.getByTestId('quick-card-codex')).toHaveAttribute(
      'data-active',
      'false'
    )

    // Submit with blank name generates {prefix}-{tierOrStrategy}-{4char}
    await user.click(
      screen.getByRole('button', { name: zh.translation['Create API Key'] })
    )
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.group).toBe('route-cost')
    expect(createdPayloads[0]?.name).toMatch(/^gpt-quality-[a-z0-9]{4}$/)
    expect(createdPayloads[0]?.selection_scope).toMatchObject({
      mode: 'routed',
      modality: 'llm',
      family: 'gpt',
      quality_gate: true,
    })
  })

  test('disables scope, rate limit, quality_gate, and model_limits in DSH direct mode while keeping quota/expiry/quantity enabled', async () => {
    const { createdPayloads } = setupWorkbenchMocks({
      previewHandler: (payload) =>
        payload.group === 'baidu'
          ? PREVIEW_DIRECT_BAIDU
          : PREVIEW_AVAILABLE_WITH_PRICE,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('quick-card-dsh'))

    expect(screen.getByRole('tab', { name: 'LLM' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'DeepSeek' })).toBeDisabled()
    expect(screen.getByLabelText('子分类')).toBeDisabled()
    expect(screen.getByLabelText('倍率上限')).toBeDisabled()
    expect(
      screen.queryByRole('switch', { name: /quality_gate/ })
    ).not.toBeInTheDocument()
    expect(screen.getByTestId('strategy-group-baidu')).toHaveAttribute(
      'data-active',
      'true'
    )
    expect(screen.getByTestId('strategy-group-quality')).toHaveAttribute(
      'data-active',
      'false'
    )
    expect(screen.getByTestId('strategy-group-route-cost')).toHaveAttribute(
      'data-active',
      'false'
    )
    expect(
      screen.getByRole('switch', { name: zh.translation['Unlimited Quota'] })
    ).not.toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByLabelText(zh.translation['Quantity'])).toBeEnabled()

    // Expand Advanced Settings and verify model_limits is disabled in direct mode
    await user.click(
      screen.getByRole('button', {
        name: new RegExp(zh.translation['Advanced Settings']),
      })
    )
    const directInputs = screen.getAllByPlaceholderText(
      zh.translation['Not applicable in direct mode']
    )
    expect(directInputs).toHaveLength(2)
    for (const input of directInputs) {
      expect(input).toBeDisabled()
    }

    await user.click(
      screen.getByRole('button', { name: zh.translation['Create API Key'] })
    )
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.group).toBe('baidu')
    expect(createdPayloads[0]?.name).toMatch(/^dsh-deepseek-[a-z0-9]{4}$/)
    expect(createdPayloads[0]?.selection_scope).toEqual({
      mode: 'direct',
      modality: 'llm',
      family: 'deepseek',
      display_tier: '',
      max_rate: null,
      quality_gate: false,
    })
  })

  test('gates High Quality presets and display_tier select with visible readonly notice when tier_calibration_ready is false', async () => {
    setupWorkbenchMocks({ capabilities: CAPABILITIES_GATED })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const notice = screen.getByTestId('tier-calibration-notice')
    expect(notice).toBeVisible()
    expect(notice).toHaveTextContent('分类准确率待校准')
    expect(screen.getByLabelText('子分类')).toBeDisabled()

    await user.click(screen.getByTestId('quick-card-codex'))
    expect(screen.getByTestId('preset-option-codex-quality')).toBeDisabled()
    expect(screen.getByTestId('preset-option-codex-value')).toBeEnabled()
  })

  test('links modality reset and auto-locks modality=llm when selecting display_tier from all', async () => {
    setupWorkbenchMocks()
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByRole('button', { name: 'GPT' }))
    await user.click(screen.getByLabelText('子分类'))
    await user.click(await screen.findByText(/gpt-fullblood/))

    expect(screen.getByTestId('locked-llm-hint')).toHaveTextContent(
      '已锁定 LLM · gpt-fullblood'
    )
    expect(screen.getByRole('tab', { name: 'LLM' })).toHaveAttribute(
      'aria-selected',
      'true'
    )

    // Switching modality resets family to all and clears display_tier
    await user.click(
      screen.getByRole('tab', { name: zh.translation['zz.modality.image'] })
    )
    expect(screen.getByRole('button', { name: '全部系列' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.queryByTestId('locked-llm-hint')).not.toBeInTheDocument()
  })

  test('toggles rate/price mode and displays missing-price fallback cleanly without leaking upstream metadata', async () => {
    setupWorkbenchMocks({
      previewHandler: (payload) =>
        payload.family === 'claude'
          ? PREVIEW_MISSING_PRICE
          : PREVIEW_AVAILABLE_WITH_PRICE,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('quick-card-codex'))
    await user.click(screen.getByTestId('preset-option-codex-value'))

    const hero = screen.getByTestId('rate-hero-box')
    expect(
      await within(hero).findByTestId('retail-rate-band')
    ).toHaveTextContent('0.22x – 0.36x')
    expect(hero).toHaveTextContent('（非计费承诺）')

    await user.click(within(hero).getByRole('button', { name: '切换为价格' }))
    expect(hero).toHaveTextContent('0.66 – 1.08 积分')
    expect(hero).toHaveTextContent('3.30 – 5.40 积分')

    // Switch to Claude where official_price_per_1m is null
    await user.click(screen.getByTestId('quick-card-claude'))
    await user.click(screen.getByTestId('preset-option-claude-value'))
    expect(
      await within(hero).findByTestId('price-unavailable-text')
    ).toHaveTextContent('暂无法换算')

    // Desensitization check
    const domText = document.body.textContent ?? ''
    expect(domText).not.toMatch(/candidate_count|upstream_group|site_id/i)
  })

  test('handles degraded non-blocking and unavailable warning without blocking create + relax actions', async () => {
    const { createdPayloads } = setupWorkbenchMocks({
      previewHandler: (payload) => {
        if (payload.max_rate != null && payload.max_rate < 0.2) {
          return PREVIEW_UNAVAILABLE_CLIPPED
        }
        return PREVIEW_DEGRADED
      },
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const hero = screen.getByTestId('rate-hero-box')
    await waitFor(() => expect(hero).toHaveAttribute('data-status', 'degraded'))
    const createBtn = screen.getByRole('button', {
      name: zh.translation['Create API Key'],
    })
    expect(createBtn).toBeEnabled()

    await user.type(screen.getByLabelText('倍率上限'), '0.1')
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'unavailable')
    )
    expect(createBtn).toBeEnabled()
    expect(hero).toHaveTextContent('号池容量上限')
    expect(hero).toHaveTextContent('仍可直接创建')

    await user.click(within(hero).getByRole('button', { name: '清空倍率上限' }))
    await waitFor(() => expect(hero).toHaveAttribute('data-status', 'degraded'))
    expect(createBtn).toBeEnabled()

    await user.type(screen.getByLabelText('倍率上限'), '0.1')
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'unavailable')
    )
    await user.click(createBtn)
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]).toMatchObject({
      group: 'route-cost',
      selection_scope: {
        mode: 'routed',
        modality: 'all',
        family: 'all',
        max_rate: 0.1,
        quality_gate: false,
      },
    })
  })

  test('allows saving in edit mode when preview is unavailable and shows top drift banner', async () => {
    const existingKey: ApiKey = {
      id: 88,
      name: 'codex-fullblood-a1b2',
      key: 'sk-mock88',
      status: 1,
      remain_quota: 0,
      used_quota: 0,
      unlimited_quota: true,
      expired_time: -1,
      created_time: 1,
      accessed_time: 0,
      group: 'route-cost',
      auto_groups: [],
      cross_group_retry: false,
      model_limits_enabled: false,
      model_limits: '',
      allow_ips: '',
      allow_user_quota_query: true,
      selection_scope: {
        mode: 'routed',
        modality: 'llm',
        family: 'gpt',
        display_tier: 'gpt-fullblood',
        max_rate: 0.1,
        quality_gate: true,
      },
    }
    const { previewCalls, updatedPayloads } = setupWorkbenchMocks({
      tokenDetail: existingKey,
      previewHandler: () => PREVIEW_UNAVAILABLE_CLIPPED,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer({ currentRow: existingKey })

    const banner = await screen.findByTestId('edit-drift-banner')
    expect(banner).toBeVisible()
    const saveBtn = screen.getByRole('button', { name: '保存更改' })
    expect(saveBtn).toBeEnabled()
    expect(saveBtn).toHaveClass('zz-workbench-primary-btn')
    expect(saveBtn.closest('.zz-workbench')).toBe(
      saveBtn.closest('[data-slot="sheet-content"]')
    )
    expect(previewCalls).toHaveLength(1)
    expect(previewCalls[0]).toMatchObject({
      group: 'route-cost',
      modality: 'llm',
      family: 'gpt',
      display_tier: 'gpt-fullblood',
      max_rate: 0.1,
      quality_gate: true,
    })

    await user.click(saveBtn)
    await waitFor(() => expect(updatedPayloads).toHaveLength(1))
    expect(updatedPayloads[0]?.id).toBe(88)
  })

  test('renders desensitized scope tags on table group cell when selection_scope is present', async () => {
    const i18n = await createTestI18n('en')
    render(
      <I18nextProvider i18n={i18n}>
        <TooltipProvider>
          <ApiKeyGroupCell
            group='route-cost'
            crossGroupRetry={false}
            shouldReduceMotion={false}
            selectionScope={{
              mode: 'routed',
              modality: 'llm',
              family: 'gpt',
              display_tier: 'gpt-fullblood',
              max_rate: 0.5,
              quality_gate: true,
            }}
          />
        </TooltipProvider>
      </I18nextProvider>
    )

    const summary = screen.getByTestId('api-key-scope-summary')
    expect(summary).toHaveTextContent('route-cost')
    expect(summary).toHaveTextContent('llm')
    expect(summary).toHaveTextContent('gpt-fullblood')
    expect(summary).toHaveTextContent('≤0.50x')
    expect(summary).toHaveTextContent('quality-gate')
  })

  test('never renders raw __none__ sentinel in Display Tier trigger across disabled, unselected, gated, and direct states', async () => {
    setupWorkbenchMocks()
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const tierTrigger = screen.getByLabelText('子分类')

    // Initial disabled state (family = all) once live calibrated capabilities resolve
    expect(tierTrigger).toBeDisabled()
    await waitFor(() =>
      expect(tierTrigger).toHaveTextContent(
        '仅 LLM 的 GPT / Claude / Grok 系列可用'
      )
    )
    expect(document.body.textContent).not.toContain('__none__')

    // Enabled unselected state (family = GPT)
    await user.click(screen.getByRole('button', { name: 'GPT' }))
    expect(tierTrigger).toBeEnabled()
    expect(tierTrigger).toHaveTextContent('不限子分类')
    expect(document.body.textContent).not.toContain('__none__')

    // Direct mode disabled state (DSH)
    await user.click(screen.getByTestId('quick-card-dsh'))
    expect(tierTrigger).toBeDisabled()
    expect(tierTrigger).toHaveTextContent('直连模式不适用')
    expect(document.body.textContent).not.toContain('__none__')
  })

  test('marks connected folder-tab contour on Codex, Claude, and DSH and renders full preset options', async () => {
    setupWorkbenchMocks({
      previewHandler: (payload) =>
        payload.group === 'baidu'
          ? PREVIEW_DIRECT_BAIDU
          : PREVIEW_AVAILABLE_WITH_PRICE,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const codexCard = screen.getByTestId('quick-card-codex')
    const claudeCard = screen.getByTestId('quick-card-claude')
    const dshCard = screen.getByTestId('quick-card-dsh')

    expect(codexCard).toHaveTextContent('3 选项')
    expect(claudeCard).toHaveTextContent('3 选项')

    // Expand Codex
    await user.click(codexCard)
    expect(codexCard).toHaveAttribute('data-expanded', 'true')
    const codexTray = screen.getByTestId('preset-options-codex')
    expect(codexTray).toHaveAttribute('data-owner', 'codex')
    expect(codexTray).toHaveTextContent(
      zh.translation['zz.presetTrayHeaderCodex']
    )
    expect(codexTray).toHaveTextContent('高性价比 GPT')
    expect(codexTray).toHaveTextContent('高质量 GPT')
    expect(codexTray).toHaveTextContent('最低成本 GPT')

    // Expand Claude
    await user.click(claudeCard)
    expect(claudeCard).toHaveAttribute('data-expanded', 'true')
    expect(codexCard).toHaveAttribute('data-expanded', 'false')
    const claudeTray = screen.getByTestId('preset-options-claude')
    expect(claudeTray).toHaveAttribute('data-owner', 'claude')
    expect(claudeTray).toHaveTextContent(
      zh.translation['zz.presetTrayHeaderClaude']
    )
    expect(claudeTray).toHaveTextContent('高性价比 Claude')
    expect(claudeTray).toHaveTextContent('高质量 Claude')
    expect(claudeTray).toHaveTextContent('最低成本 Claude')

    // Click DSH -> expands single-column panel and applies direct mode
    await user.click(dshCard)
    expect(dshCard).toHaveAttribute('data-expanded', 'true')
    const dshTray = screen.getByTestId('preset-options-dsh')
    expect(dshTray).toHaveAttribute('data-owner', 'dsh')
    expect(dshTray).toHaveTextContent('DeepSeek 最新版')
    expect(dshTray).toHaveTextContent('百度直连通道 · 旁路策略路由')
    expect(screen.getByTestId('direct-channel-notice')).toHaveTextContent(
      zh.translation['zz.directChannelNotice']
    )
  })

  test('renders 5 strategy cards in fixed order inside zz-strategy-grid with Chinese business descriptions and no quality_gate switch', async () => {
    setupWorkbenchMocks()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const grid = screen.getByTestId('strategy-groups-grid')
    expect(grid).toHaveClass('zz-strategy-grid')

    const cards = within(grid).getAllByRole('button')
    expect(cards.map((el) => el.getAttribute('data-testid'))).toEqual([
      'strategy-group-route-cost',
      'strategy-group-quality',
      'strategy-group-route-cache',
      'strategy-group-route-fast',
      'strategy-group-baidu',
    ])

    const costCard = screen.getByTestId('strategy-group-route-cost')
    const qualityCard = screen.getByTestId('strategy-group-quality')
    const cacheCard = screen.getByTestId('strategy-group-route-cache')
    const fastCard = screen.getByTestId('strategy-group-route-fast')
    const baiduCard = screen.getByTestId('strategy-group-baidu')

    expect(costCard).toHaveTextContent('低价')
    expect(costCard).toHaveTextContent('按零售价从低到高路由')
    expect(costCard.textContent).not.toContain('route-cost')

    expect(qualityCard).toHaveTextContent('防降智')
    expect(qualityCard).toHaveTextContent('仅走降智打靶合格通道')
    expect(qualityCard.textContent).not.toContain('route-cost')

    expect(cacheCard).toHaveTextContent('长任务')
    expect(cacheCard).toHaveTextContent('按缓存加权成本优先')
    expect(cacheCard.textContent).not.toContain('route-cache')

    expect(fastCard).toHaveTextContent('极速')
    expect(fastCard).toHaveTextContent('即将开放')
    expect(fastCard.textContent).not.toContain('route-fast')

    expect(baiduCard).toHaveTextContent('百度直连')
    expect(baiduCard).toHaveTextContent('直连基线（旁路策略路由）')
    expect(baiduCard.textContent).not.toContain('baidu')

    expect(
      screen.queryByRole('switch', { name: /quality_gate/ })
    ).not.toBeInTheDocument()
  })

  test('enforces single-select mutual exclusion between 经济 and 打靶保真 and maps to route-cost + quality_gate', async () => {
    const { previewCalls, createdPayloads } = setupWorkbenchMocks({
      previewHandler: (payload) => {
        if (payload.group === 'baidu') return PREVIEW_DIRECT_BAIDU
        return PREVIEW_AVAILABLE_WITH_PRICE
      },
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const costCard = screen.getByTestId('strategy-group-route-cost')
    const qualityCard = screen.getByTestId('strategy-group-quality')
    const cacheCard = screen.getByTestId('strategy-group-route-cache')
    const baiduCard = screen.getByTestId('strategy-group-baidu')

    const nameInput = screen
      .getByTestId('key-selection-workbench')
      .querySelector('input[name="name"]') as HTMLInputElement

    // Initial: 经济 selected (route-cost + quality_gate=false)
    expect(costCard).toHaveAttribute('data-active', 'true')
    expect(qualityCard).toHaveAttribute('data-active', 'false')
    expect(nameInput.placeholder).toContain('zz-cost-a1b2')

    // Click 打靶保真 -> group='route-cost', quality_gate=true
    await user.click(qualityCard)
    expect(qualityCard).toHaveAttribute('data-active', 'true')
    expect(costCard).toHaveAttribute('data-active', 'false')
    expect(cacheCard).toHaveAttribute('data-active', 'false')
    expect(baiduCard).toHaveAttribute('data-active', 'false')
    expect(nameInput.placeholder).toContain('zz-quality-a1b2')
    await waitFor(() =>
      expect(
        previewCalls.some(
          (call) => call.group === 'route-cost' && call.quality_gate === true
        )
      ).toBe(true)
    )

    // Click 长任务 -> group='route-cache', quality_gate=false
    await user.click(cacheCard)
    expect(cacheCard).toHaveAttribute('data-active', 'true')
    expect(qualityCard).toHaveAttribute('data-active', 'false')
    expect(costCard).toHaveAttribute('data-active', 'false')
    await waitFor(() =>
      expect(
        previewCalls.some(
          (call) => call.group === 'route-cache' && call.quality_gate === false
        )
      ).toBe(true)
    )

    // Quick preset linkage: 高性价比 GPT -> highlights 打靶保真; 最低成本 GPT -> highlights 经济
    await user.click(screen.getByTestId('quick-card-codex'))
    await user.click(screen.getByTestId('preset-option-codex-value'))
    expect(qualityCard).toHaveAttribute('data-active', 'true')
    expect(costCard).toHaveAttribute('data-active', 'false')

    await user.click(screen.getByTestId('preset-option-codex-cost'))
    expect(costCard).toHaveAttribute('data-active', 'true')
    expect(qualityCard).toHaveAttribute('data-active', 'false')

    // Click 打靶保真 and submit -> verifies underlying route-cost + quality_gate: true
    await user.click(qualityCard)
    await user.click(
      screen.getByRole('button', { name: zh.translation['Create API Key'] })
    )
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.group).toBe('route-cost')
    expect(createdPayloads[0]?.selection_scope).toMatchObject({
      mode: 'routed',
      quality_gate: true,
    })
  })

  test('switches highlight from 打靶保真 back to 经济 when clicking Disable Quality Guard in preview panel', async () => {
    setupWorkbenchMocks({
      previewHandler: (payload) =>
        payload.quality_gate
          ? PREVIEW_UNAVAILABLE_CLIPPED
          : PREVIEW_AVAILABLE_WITH_PRICE,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const costCard = screen.getByTestId('strategy-group-route-cost')
    const qualityCard = screen.getByTestId('strategy-group-quality')

    await user.click(qualityCard)
    expect(qualityCard).toHaveAttribute('data-active', 'true')
    expect(costCard).toHaveAttribute('data-active', 'false')

    const hero = screen.getByTestId('rate-hero-box')
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'unavailable')
    )
    await user.click(
      within(hero).getByRole('button', {
        name: zh.translation['Disable Quality Guard'],
      })
    )
    expect(qualityCard).toHaveAttribute('data-active', 'false')
    expect(costCard).toHaveAttribute('data-active', 'true')
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'available')
    )
  })

  test('highlights at most one top shortcut card when switching from DSH to Codex, Claude, or Expert', async () => {
    setupWorkbenchMocks({
      previewHandler: (payload) =>
        payload.group === 'baidu'
          ? PREVIEW_DIRECT_BAIDU
          : PREVIEW_AVAILABLE_WITH_PRICE,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    const codexCard = screen.getByTestId('quick-card-codex')
    const claudeCard = screen.getByTestId('quick-card-claude')
    const dshCard = screen.getByTestId('quick-card-dsh')
    const expertCard = screen.getByTestId('quick-card-expert')

    const expectSingleTopActive = (activeId: string) => {
      for (const [id, el] of [
        ['codex', codexCard],
        ['claude', claudeCard],
        ['dsh', dshCard],
        ['expert', expertCard],
      ] as const) {
        expect(el).toHaveAttribute(
          'data-active',
          id === activeId ? 'true' : 'false'
        )
      }
    }

    // Click DSH -> only DSH highlighted
    await user.click(dshCard)
    expectSingleTopActive('dsh')
    expect(dshCard).toHaveAttribute('data-expanded', 'true')

    // Click Codex -> DSH loses highlight and expanded state; only Codex highlighted
    await user.click(codexCard)
    expectSingleTopActive('codex')
    expect(dshCard).toHaveAttribute('data-expanded', 'false')
    expect(codexCard).toHaveAttribute('data-expanded', 'true')

    // Click Claude -> only Claude highlighted
    await user.click(claudeCard)
    expectSingleTopActive('claude')
    expect(dshCard).toHaveAttribute('data-expanded', 'false')
    expect(codexCard).toHaveAttribute('data-expanded', 'false')
    expect(claudeCard).toHaveAttribute('data-expanded', 'true')

    // Reverse scenario: apply Codex preset -> expand Claude -> only Claude highlighted
    await user.click(codexCard)
    await user.click(screen.getByTestId('preset-option-codex-value'))
    expectSingleTopActive('codex')

    await user.click(claudeCard)
    expectSingleTopActive('claude')
    expect(codexCard).toHaveAttribute('data-expanded', 'false')

    // Switch back to DSH then Expert
    await user.click(dshCard)
    expectSingleTopActive('dsh')
    await user.click(expertCard)
    expectSingleTopActive('expert')
    expect(dshCard).toHaveAttribute('data-expanded', 'false')
  })

  test('renders all 8 modality tabs and all 10 model family pills completely', async () => {
    setupWorkbenchMocks()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')

    const modalityTablist = screen.getByRole('tablist', { name: '模态' })
    const modalityTabs = within(modalityTablist).getAllByRole('tab')
    expect(modalityTabs.map((el) => el.textContent)).toEqual([
      '全部',
      'LLM',
      '生图',
      '生视频',
      '语音·实时',
      'Embedding',
      'Rerank',
      '其它',
    ])

    for (const familyLabel of [
      '全部系列',
      'GPT',
      'Claude',
      'Gemini',
      'Grok',
      'GLM',
      'DeepSeek',
      'Kimi',
      'Qwen',
      'Other',
    ]) {
      expect(
        screen.getByRole('button', { name: familyLabel })
      ).toBeInTheDocument()
    }
  })

  test('renders 1320px workbench immediately on frame 0 while /api/zz/capabilities is pending and skips redundant group queries', async () => {
    let resolveCapabilities!: (value: { data: unknown }) => void
    const pendingCapabilities = new Promise<{ data: unknown }>((resolve) => {
      resolveCapabilities = resolve
    })
    const { getCalls } = setupWorkbenchMocks({
      capabilitiesPromise: pendingCapabilities,
    })

    await renderWorkbenchDrawer()

    // Synchronously on frame 0 (before /api/zz/capabilities resolves):
    const workbench = screen.getByTestId('key-selection-workbench')
    expect(workbench).toBeInTheDocument()
    expect(workbench.closest('.zz-workbench')).not.toBeNull()
    expect(
      screen.queryByText(zh.translation['Select a group'])
    ).not.toBeInTheDocument()
    // Default placeholder shows Calculating... rather than 暂无 while capabilities is pending
    const hero = screen.getByTestId('rate-hero-box')
    expect(hero).toHaveTextContent(zh.translation['Calculating...'])
    expect(hero).not.toHaveTextContent(
      zh.translation['zz.previewUnavailableHero']
    )
    // Default fallback has route-cache disabled until live capabilities arrive
    expect(screen.getByTestId('strategy-group-route-cache')).toBeDisabled()

    // Redundant legacy queries must NOT fire in workbench mode
    expect(getCalls).not.toContain('/api/user/self/groups')
    expect(getCalls).not.toContain('/api/token/auto-groups')

    // Resolve live capabilities and verify smooth upgrade without legacy group queries
    await act(async () => {
      resolveCapabilities({ data: CAPABILITIES_CALIBRATED })
    })

    await waitFor(() =>
      expect(screen.getByTestId('strategy-group-route-cache')).toBeEnabled()
    )
    expect(getCalls).not.toContain('/api/user/self/groups')
    expect(getCalls).not.toContain('/api/token/auto-groups')
  })

  test('persists capabilities to localStorage for frame-0 reuse and falls back to native form on 404 even with cache', async () => {
    const capabilitiesWithVolcano: KeySelectionCapabilities = {
      ...CAPABILITIES_CALIBRATED,
      groups: [
        ...CAPABILITIES_CALIBRATED.groups,
        { id: 'volcano', label: '火山直连', mode: 'direct', status: 'open' },
      ],
      direct_models: {
        baidu: ['deepseek-v4.1-flash-1017', 'kimi-k3.1-pro'],
        volcano: ['doubao-pro-256k'],
      },
    }

    setupWorkbenchMocks({ capabilities: capabilitiesWithVolcano })
    await renderWorkbenchDrawer()

    await waitFor(() =>
      expect(screen.getByTestId('strategy-group-volcano')).toBeEnabled()
    )
    expect(
      localStorage.getItem(KEY_SELECTION_CAPABILITIES_STORAGE_KEY)
    ).toContain('volcano')

    cleanup()

    // Reopen while /api/zz/capabilities is pending -> frame 0 uses cached capabilities (includes volcano!)
    let rejectCapabilities!: (err: Error) => void
    const pendingThenFail = new Promise<{ data: unknown }>(
      (_resolve, reject) => {
        rejectCapabilities = reject
      }
    )
    setupWorkbenchMocks({ capabilitiesPromise: pendingThenFail })
    await renderWorkbenchDrawer({ lng: 'en' })

    expect(screen.getByTestId('key-selection-workbench')).toBeInTheDocument()
    expect(screen.getByTestId('strategy-group-volcano')).toBeEnabled()

    // When /api/zz/capabilities errors (404), drawer falls back cleanly to 620px native form
    await act(async () => {
      rejectCapabilities(new Error('404 Not Found'))
    })

    const saveBtn = await screen.findByRole('button', { name: 'Save changes' })
    await waitFor(() => expect(saveBtn).toBeEnabled())
    expect(
      screen.queryByTestId('key-selection-workbench')
    ).not.toBeInTheDocument()
    expect(screen.getByText('Group')).toBeInTheDocument()
  })

  test('prefetches /api/zz/capabilities on /keys page mount', async () => {
    const { getCalls } = setupWorkbenchMocks()
    const i18n = await createTestI18n('zhCN')
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    clients.push(queryClient)

    const root = createRootRoute()
    const auth = createRoute({
      getParentRoute: () => root,
      id: '_authenticated',
    })
    const keysRoute = createRoute({
      getParentRoute: () => auth,
      path: 'keys/',
      component: ApiKeys,
    })
    const router = createRouter({
      routeTree: root.addChildren([auth.addChildren([keysRoute])]),
      history: createMemoryHistory({ initialEntries: ['/keys/'] }),
    })
    await router.load()

    render(
      <QueryClientProvider client={queryClient}>
        <I18nextProvider i18n={i18n}>
          <TooltipProvider>
            <RouterProvider router={router} />
          </TooltipProvider>
        </I18nextProvider>
      </QueryClientProvider>
    )

    await waitFor(() => expect(getCalls).toContain('/api/zz/capabilities'))
    await waitFor(() =>
      expect(queryClient.getQueryData(['key-selection-capabilities'])).toEqual(
        CAPABILITIES_CALIBRATED
      )
    )
    expect(
      localStorage.getItem(KEY_SELECTION_CAPABILITIES_STORAGE_KEY)
    ).not.toBeNull()
  })

  test('debounces rapid max_rate typing by 150ms into a single rate-preview request and syncs immediately on clear', async () => {
    const { previewCalls } = setupWorkbenchMocks()
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await waitFor(() => expect(previewCalls.length).toBeGreaterThanOrEqual(1))
    const initialCount = previewCalls.length

    const maxRateInput = screen.getByLabelText('倍率上限')
    await user.type(maxRateInput, '0.35')

    await waitFor(() =>
      expect(previewCalls.slice(initialCount)).toHaveLength(1)
    )
    expect(previewCalls.at(-1)?.max_rate).toBe(0.35)

    // Clearing max_rate syncs immediately without waiting for debounce
    const countBeforeClear = previewCalls.length
    await user.click(
      screen.getByRole('button', { name: zh.translation['Clear'] })
    )
    await waitFor(() =>
      expect(previewCalls.length).toBeGreaterThan(countBeforeClear)
    )
    expect(previewCalls.at(-1)?.max_rate).toBeNull()
  })

  test('direct mode defaults to manual price view (D1), toggles to single equivalent rate without routed copy, and supports generic direct groups', async () => {
    const capabilitiesWithMultiDirect: KeySelectionCapabilities = {
      ...CAPABILITIES_CALIBRATED,
      groups: [
        ...CAPABILITIES_CALIBRATED.groups,
        { id: 'volcano', label: '火山直连', mode: 'direct', status: 'open' },
      ],
      direct_models: {
        baidu: ['deepseek-v4.1-flash-1017', 'kimi-k3.1-pro'],
        volcano: ['kimi-k3.1-pro', 'doubao-pro-256k'],
      },
    }
    const previewVolcanoKimi: RatePreviewResponse = {
      status: 'available',
      estimated_rate: 0.4,
      jump_rate: 0.4,
      display_low: '0.40',
      display_high: '0.40',
      has_backup: false,
      clip_reasons: [],
      snapshot_version: 'direct:1766316001',
      official_price_per_1m: { input_usd: 1.0, output_usd: 4.0 },
      direct_channel_preview: {
        group: 'volcano',
        mode: 'direct',
        pricing_source: 'newapi_manual',
        quota_type: 0,
        input_usd_per_1m: 0.4,
        output_usd_per_1m: 1.2,
        per_request_usd: null,
        equivalent_rate: 0.4,
        models: ['kimi-k3.1-pro', 'doubao-pro-256k'],
      },
    }
    const { createdPayloads } = setupWorkbenchMocks({
      capabilities: capabilitiesWithMultiDirect,
      previewHandler: (payload) => {
        if (payload.group === 'baidu') return PREVIEW_DIRECT_BAIDU
        if (payload.group === 'volcano') return previewVolcanoKimi
        return PREVIEW_AVAILABLE_WITH_PRICE
      },
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('strategy-group-baidu'))

    const hero = screen.getByTestId('rate-hero-box')
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'available')
    )

    // Default view for direct mode is manual price view (output 0.42 != official 1.68 * 0.5 = 0.84)
    expect(
      await within(hero).findByTestId('direct-input-price')
    ).toHaveTextContent('0.28 积分')
    expect(within(hero).getByTestId('direct-output-price')).toHaveTextContent(
      '0.42 积分'
    )
    expect(hero).not.toHaveTextContent('0.84 积分')
    expect(hero).not.toHaveTextContent(
      zh.translation['zz.previewUnavailableHero']
    )
    expect(hero).not.toHaveTextContent('无备用节点')
    expect(hero).not.toHaveTextContent('首跳约')

    // Toggle to rate view -> shows single equivalent rate 0.50x without routed-only copy
    await user.click(within(hero).getByRole('button', { name: '切换为倍率' }))
    expect(within(hero).getByTestId('retail-rate-band')).toHaveTextContent(
      '0.50x'
    )
    expect(
      within(hero).getByTestId('retail-rate-band').textContent
    ).not.toContain('–')
    expect(hero).not.toHaveTextContent('首跳约')
    expect(hero).not.toHaveTextContent('无备用节点')

    // Select second dynamic direct group (volcano) -> defaults back to manual price view, does not hardcode deepseek
    await user.click(screen.getByTestId('strategy-group-volcano'))
    expect(
      await within(hero).findByTestId('direct-input-price')
    ).toHaveTextContent('0.40 积分')
    expect(within(hero).getByTestId('direct-output-price')).toHaveTextContent(
      '1.20 积分'
    )

    await user.click(
      screen.getByRole('button', { name: zh.translation['Create API Key'] })
    )
    await waitFor(() => expect(createdPayloads).toHaveLength(1))
    expect(createdPayloads[0]?.group).toBe('volcano')
    expect(createdPayloads[0]?.name).toMatch(/^volcano-direct-[a-z0-9]{4}$/)
    expect(createdPayloads[0]?.selection_scope).toMatchObject({
      mode: 'direct',
      modality: 'llm',
      family: 'kimi',
      display_tier: '',
      max_rate: null,
      quality_gate: false,
    })
  })

  test('direct mode shows manual price even when official price is missing (display_low=null) and shows 暂无法换算 in rate view', async () => {
    const directMissingOfficial: RatePreviewResponse = {
      status: 'available',
      estimated_rate: null,
      jump_rate: null,
      display_low: null,
      display_high: null,
      has_backup: false,
      clip_reasons: [],
      snapshot_version: 'direct:1766316002',
      official_price_per_1m: null,
      direct_channel_preview: {
        group: 'baidu',
        mode: 'direct',
        pricing_source: 'newapi_manual',
        quota_type: 0,
        input_usd_per_1m: 0.3,
        output_usd_per_1m: 0.9,
        per_request_usd: null,
        equivalent_rate: null,
        models: ['deepseek-v4.1-flash-1017'],
      },
    }
    setupWorkbenchMocks({
      capabilities: {
        ...CAPABILITIES_CALIBRATED,
        direct_models: { baidu: ['deepseek-v4.1-flash-1017'] },
      },
      previewHandler: (payload) =>
        payload.group === 'baidu'
          ? directMissingOfficial
          : PREVIEW_AVAILABLE_WITH_PRICE,
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('strategy-group-baidu'))

    const hero = screen.getByTestId('rate-hero-box')
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'available')
    )
    expect(
      await within(hero).findByTestId('direct-input-price')
    ).toHaveTextContent('0.30 积分')
    expect(within(hero).getByTestId('direct-output-price')).toHaveTextContent(
      '0.90 积分'
    )
    expect(hero).not.toHaveTextContent(
      zh.translation['zz.previewUnavailableHero']
    )

    // Toggle to rate view -> 暂无法换算
    await user.click(within(hero).getByRole('button', { name: '切换为倍率' }))
    expect(
      within(hero).getByTestId('price-unavailable-text')
    ).toHaveTextContent('暂无法换算')

    // Toggle back to price view -> manual price still shown cleanly
    await user.click(within(hero).getByRole('button', { name: '切换为价格' }))
    expect(within(hero).getByTestId('direct-input-price')).toHaveTextContent(
      '0.30 积分'
    )
    expect(within(hero).getByTestId('direct-output-price')).toHaveTextContent(
      '0.90 积分'
    )
  })

  test('direct mode renders per-request price (quota_type=1) and shows 暂无 when manual price is unavailable', async () => {
    const directPerRequest: RatePreviewResponse = {
      status: 'available',
      estimated_rate: null,
      jump_rate: null,
      display_low: null,
      display_high: null,
      has_backup: false,
      clip_reasons: [],
      snapshot_version: 'direct:1766316003',
      official_price_per_1m: null,
      direct_channel_preview: {
        group: 'baidu',
        mode: 'direct',
        pricing_source: 'newapi_manual',
        quota_type: 1,
        input_usd_per_1m: null,
        output_usd_per_1m: null,
        per_request_usd: 0.05,
        equivalent_rate: null,
        models: ['ernie-image-v1', 'unpriced-model'],
      },
    }
    const directUnavailable: RatePreviewResponse = {
      status: 'unavailable',
      estimated_rate: null,
      jump_rate: null,
      display_low: null,
      display_high: null,
      has_backup: false,
      clip_reasons: [],
      snapshot_version: 'direct:1766316003',
      official_price_per_1m: null,
      direct_channel_preview: {
        group: 'baidu',
        mode: 'direct',
        pricing_source: 'newapi_manual',
        quota_type: null,
        input_usd_per_1m: null,
        output_usd_per_1m: null,
        per_request_usd: null,
        equivalent_rate: null,
        models: ['ernie-image-v1', 'unpriced-model'],
      },
    }
    setupWorkbenchMocks({
      capabilities: {
        ...CAPABILITIES_CALIBRATED,
        direct_models: { baidu: ['ernie-image-v1', 'unpriced-model'] },
      },
      previewHandler: (payload) => {
        if (payload.group === 'baidu') {
          return payload.sample_model === 'unpriced-model'
            ? directUnavailable
            : directPerRequest
        }
        return PREVIEW_AVAILABLE_WITH_PRICE
      },
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('strategy-group-baidu'))

    const hero = screen.getByTestId('rate-hero-box')
    expect(
      await within(hero).findByTestId('direct-per-request-price')
    ).toHaveTextContent('0.05 积分')
    expect(hero).toHaveTextContent(zh.translation['Per request'])

    // Rate view for per-request shows 暂无法换算
    await user.click(within(hero).getByRole('button', { name: '切换为倍率' }))
    expect(
      within(hero).getByTestId('price-unavailable-text')
    ).toHaveTextContent('暂无法换算')

    // Switch to unpriced direct model -> honestly shows 暂无
    await user.click(
      within(hero).getByRole('button', { name: 'unpriced-model' })
    )
    await waitFor(() =>
      expect(hero).toHaveAttribute('data-status', 'unavailable')
    )
    expect(hero).toHaveTextContent(zh.translation['zz.previewUnavailableHero'])
  })

  test('lists dynamic direct_models in preview selector, updates price on model switch, and restores routed rate view when returning to route-cost', async () => {
    const previewBaiduKimi: RatePreviewResponse = {
      status: 'available',
      estimated_rate: 0.6,
      jump_rate: 0.6,
      display_low: '0.60',
      display_high: '0.60',
      has_backup: false,
      clip_reasons: [],
      snapshot_version: 'direct:1766316004',
      official_price_per_1m: { input_usd: 1.0, output_usd: 3.0 },
      direct_channel_preview: {
        group: 'baidu',
        mode: 'direct',
        pricing_source: 'newapi_manual',
        quota_type: 0,
        input_usd_per_1m: 0.6,
        output_usd_per_1m: 1.8,
        per_request_usd: null,
        equivalent_rate: 0.6,
        models: ['deepseek-v4.1-flash-1017', 'kimi-k3.1-pro'],
      },
    }
    const { previewCalls } = setupWorkbenchMocks({
      capabilities: {
        ...CAPABILITIES_CALIBRATED,
        direct_models: {
          baidu: ['deepseek-v4.1-flash-1017', 'kimi-k3.1-pro'],
        },
      },
      previewHandler: (payload) => {
        if (payload.group === 'baidu') {
          return payload.sample_model === 'kimi-k3.1-pro'
            ? previewBaiduKimi
            : PREVIEW_DIRECT_BAIDU
        }
        return PREVIEW_AVAILABLE_WITH_PRICE
      },
    })
    const user = userEvent.setup()
    await renderWorkbenchDrawer()

    await screen.findByTestId('key-selection-workbench')
    await user.click(screen.getByTestId('strategy-group-baidu'))

    const hero = screen.getByTestId('rate-hero-box')
    expect(
      await within(hero).findByTestId('direct-input-price')
    ).toHaveTextContent('0.28 积分')
    expect(
      within(hero).getByRole('button', { name: 'deepseek-v4.1-flash-1017' })
    ).toBeInTheDocument()
    expect(
      within(hero).getByRole('button', { name: 'kimi-k3.1-pro' })
    ).toBeInTheDocument()

    // Switch direct model to kimi-k3.1-pro -> sends new sample_model and updates price
    await user.click(
      within(hero).getByRole('button', { name: 'kimi-k3.1-pro' })
    )
    await waitFor(() =>
      expect(
        previewCalls.some(
          (call) =>
            call.group === 'baidu' && call.sample_model === 'kimi-k3.1-pro'
        )
      ).toBe(true)
    )
    expect(
      await within(hero).findByTestId('direct-input-price')
    ).toHaveTextContent('0.60 积分')
    expect(within(hero).getByTestId('direct-output-price')).toHaveTextContent(
      '1.80 积分'
    )

    // Switch back to route-cost -> automatically restores routed rate view (priceMode=false)
    // and resets sampleModel away from direct-only custom model
    await user.click(screen.getByTestId('strategy-group-route-cost'))
    expect(
      await within(hero).findByTestId('retail-rate-band')
    ).toHaveTextContent('0.22x – 0.36x')
    expect(
      within(hero).getByRole('button', { name: '切换为价格' })
    ).toBeInTheDocument()
    const routedCalls = previewCalls.filter(
      (call) => call.group === 'route-cost'
    )
    const lastRoutedReq = routedCalls.at(-1)
    expect(lastRoutedReq?.sample_model).not.toBe('kimi-k3.1-pro')
    expect(lastRoutedReq?.sample_model).toBe('gpt-5.4')
  })
})
