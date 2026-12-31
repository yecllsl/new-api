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

import type { KeySelectionCapabilities } from '../../types'
import {
  buildSelectionScopePayload,
  convertOfficialPriceRange,
  DEFAULT_RETAIL_MARKUP,
  DISPLAY_TIER_CONFIG,
  FAMILY_TIERS,
  formatDesensitizedScopeTags,
  formatPreviewBand,
  formatRetailRange,
  formatRetailRate,
  generateAutoKeyName,
  getSampleModelOptions,
  hydrateSelectionState,
  KEY_SELECTION_FAMILIES,
  KEY_SELECTION_MODALITIES,
  parseClipReasons,
} from '../key-selection'

const capabilitiesFixture: KeySelectionCapabilities = {
  groups: [
    { id: 'route-cost', label: '经济', mode: 'routed', status: 'open' },
    { id: 'route-cache', label: '长任务', mode: 'routed', status: 'open' },
    { id: 'route-fast', label: '极速', mode: 'routed', status: 'coming_soon' },
    { id: 'baidu', label: '百度直连', mode: 'direct', status: 'open' },
  ],
  tier_calibration_ready: true,
  tier_calibration_notice: '分类准确率待校准',
  default_markup: 1.0,
  sample_models: {
    'llm:gpt': 'gpt-5',
    'llm:claude': 'claude-sonnet-4-5',
  },
  official_prices_ready: true,
}

describe('key-selection domain helpers', () => {
  test('exposes canonical modalities, families, and display tiers without unknown', () => {
    expect(KEY_SELECTION_MODALITIES).toEqual([
      'all',
      'llm',
      'image',
      'video',
      'audio',
      'embedding',
      'rerank',
      'other',
    ])
    expect(KEY_SELECTION_FAMILIES).toEqual([
      'all',
      'gpt',
      'claude',
      'gemini',
      'grok',
      'glm',
      'deepseek',
      'kimi',
      'qwen',
      'other',
    ])
    expect(FAMILY_TIERS.gpt).toEqual([
      'gpt-plus',
      'gpt-pro',
      'gpt-fullblood',
      'gpt-official',
    ])
    expect(FAMILY_TIERS.claude).toEqual([
      'claude-kiro',
      'claude-cursor',
      'claude-max',
      'claude-official',
    ])
    expect(FAMILY_TIERS.grok).toEqual([
      'grok-free',
      'grok-cursor',
      'grok-super',
      'grok-heavy',
      'grok-official',
    ])
    expect(Object.keys(DISPLAY_TIER_CONFIG)).not.toContain('unknown')
    for (const tiers of Object.values(FAMILY_TIERS)) {
      expect(tiers).not.toContain('unknown')
    }
  })

  test('formats retail rates with <=1 two decimals and >1 one decimal, collapsing equal bounds', () => {
    expect(formatRetailRate(0.22)).toBe('0.22')
    expect(formatRetailRate(0.165)).toBe('0.17')
    expect(formatRetailRate(1)).toBe('1.00')
    expect(formatRetailRate(1.32)).toBe('1.3')

    expect(DEFAULT_RETAIL_MARKUP).toBe(1.0)
    expect(formatRetailRange(0.22, 0.33)).toEqual({
      low: '0.22',
      high: '0.33',
      collapsed: false,
      text: '0.22x – 0.33x',
    })
    expect(formatRetailRange(0.22, 0.33, 1.1)).toEqual({
      low: '0.22',
      high: '0.36',
      collapsed: false,
      text: '0.22x – 0.36x',
    })
    expect(formatRetailRange(1.32, 1.32)).toEqual({
      low: '1.3',
      high: '1.3',
      collapsed: true,
      text: '1.3x',
    })
    expect(formatRetailRange(1.32, 1.32, 1.1)).toEqual({
      low: '1.3',
      high: '1.5',
      collapsed: false,
      text: '1.3x – 1.5x',
    })
    expect(formatRetailRange(0.1, 0.092)).toEqual({
      low: '0.10',
      high: '0.09',
      collapsed: false,
      text: '0.10x – 0.09x',
    })
    expect(formatRetailRange(0.1, 0.092, 1.1)).toEqual({
      low: '0.10',
      high: '0.10',
      collapsed: true,
      text: '0.10x',
    })
    expect(
      formatPreviewBand({
        estimated_rate: 1.1,
        jump_rate: 1.1,
        display_low: '1.1',
        display_high: '1.1',
      })
    ).toEqual({
      low: '1.1',
      high: '1.1',
      collapsed: true,
      text: '1.1x',
    })
  })

  test('converts official_price_per_1m when present and returns null when missing', () => {
    expect(
      convertOfficialPriceRange({ input_usd: 3, output_usd: 15 }, 0.22, 0.36)
    ).toEqual({
      inputRange: '0.66 – 1.08 积分',
      outputRange: '3.30 – 5.40 积分',
    })
    expect(convertOfficialPriceRange(null, 0.22, 0.36)).toBeNull()
    expect(
      convertOfficialPriceRange({ input_usd: 3, output_usd: 15 }, null, 0.36)
    ).toBeNull()
  })

  test('parses clip_reasons including quality gate and pool cap', () => {
    expect(
      parseClipReasons([
        'clipped_by_max_rate',
        'clipped_by_tier',
        'clipped_by_quality_gate',
        'clipped_by_pool_cap',
      ])
    ).toEqual({
      clippedByMaxRate: true,
      clippedByTier: true,
      clippedByQualityGate: true,
      clippedByPoolCap: true,
      unknownReasons: [],
    })
  })

  test('generates {prefix}-{tierOrStrategy}-{4char} auto names for preset, expert, and direct modes', () => {
    expect(
      generateAutoKeyName({
        group: 'route-cost',
        modality: 'llm',
        family: 'gpt',
        displayTier: '',
        activeOptionId: 'codex-value',
        suffix: 'A1b2',
      })
    ).toBe('codex-value-a1b2')

    expect(
      generateAutoKeyName({
        group: 'baidu',
        modality: 'llm',
        family: 'deepseek',
        suffix: 'c3d4',
      })
    ).toBe('dsh-deepseek-c3d4')

    expect(
      generateAutoKeyName({
        group: 'route-cache',
        modality: 'llm',
        family: 'claude',
        displayTier: 'claude-max',
        suffix: 'e5f6',
      })
    ).toBe('claude-max-e5f6')

    expect(
      generateAutoKeyName({
        group: 'route-cost',
        modality: 'image',
        family: 'all',
        suffix: '9x8y',
      })
    ).toBe('image-cost-9x8y')

    expect(
      generateAutoKeyName({
        group: 'route-cost',
        modality: 'all',
        family: 'all',
        qualityGate: true,
        suffix: 'a1b2',
      })
    ).toBe('zz-quality-a1b2')

    expect(
      generateAutoKeyName({
        group: 'route-cost',
        modality: 'llm',
        family: 'gpt',
        qualityGate: true,
        suffix: 'a1b2',
      })
    ).toBe('gpt-quality-a1b2')

    expect(
      generateAutoKeyName({
        group: 'route-cost',
        modality: 'llm',
        family: 'gpt',
        displayTier: 'gpt-fullblood',
        qualityGate: true,
        suffix: 'a1b2',
      })
    ).toBe('gpt-fullblood-a1b2')

    expect(
      generateAutoKeyName({
        group: 'route-cost',
        modality: 'llm',
        family: 'gpt',
        qualityGate: true,
        activeOptionId: 'codex-value',
        suffix: 'a1b2',
      })
    ).toBe('codex-value-a1b2')
  })

  test('builds and hydrates selection_scope respecting direct mode and tier calibration gate', () => {
    expect(
      buildSelectionScopePayload({
        group: 'baidu',
        mode: 'direct',
        modality: 'llm',
        family: 'deepseek',
        displayTier: 'gpt-fullblood',
        maxRate: '0.5',
        qualityGate: true,
        tierCalibrationReady: true,
      })
    ).toEqual({
      mode: 'direct',
      modality: 'llm',
      family: 'deepseek',
      display_tier: '',
      max_rate: null,
      quality_gate: false,
    })

    expect(
      buildSelectionScopePayload({
        group: 'route-cost',
        mode: 'routed',
        modality: 'all',
        family: 'gpt',
        displayTier: 'gpt-fullblood',
        maxRate: '0.5',
        qualityGate: true,
        tierCalibrationReady: false,
      })
    ).toEqual({
      mode: 'routed',
      modality: 'all',
      family: 'gpt',
      display_tier: '',
      max_rate: 0.5,
      quality_gate: true,
    })

    expect(
      hydrateSelectionState({
        group: 'baidu',
        selectionScope: {
          mode: 'direct',
          modality: 'llm',
          family: 'deepseek',
          display_tier: '',
          max_rate: null,
          quality_gate: false,
        },
        capabilities: capabilitiesFixture,
      })
    ).toEqual({
      group: 'baidu',
      mode: 'direct',
      modality: 'llm',
      family: 'deepseek',
      displayTier: '',
      maxRate: '',
      qualityGate: false,
    })

    expect(
      formatDesensitizedScopeTags({
        mode: 'routed',
        modality: 'llm',
        family: 'gpt',
        display_tier: 'gpt-fullblood',
        max_rate: 0.5,
        quality_gate: true,
      })
    ).toEqual(['llm', 'gpt', 'gpt-fullblood', '≤0.50x', 'quality-gate'])
  })

  test('filters live userModels by modality and family and puts mock options after non-mock', () => {
    const options = getSampleModelOptions({
      modality: 'llm',
      family: 'gpt',
      sampleModelsMap: {
        'llm:gpt': 'gpt-5.4',
        'llm:claude': 'claude-sonnet-4-6',
      },
      userModels: [
        'claude-sonnet-4-6',
        'gpt-5.4-mock',
        'gpt-6-astra',
        'gpt-6.1-sol',
        'gemini-3.1-pro',
        'gpt-image-1.5',
      ],
    })
    expect(options.slice(0, 4)).toEqual([
      'gpt-5.4',
      'gpt-6-astra',
      'gpt-6.1-sol',
      'gpt-5.4-mock',
    ])
    expect(options).not.toContain('claude-sonnet-4-6')
    expect(options).not.toContain('gemini-3.1-pro')
    expect(options).not.toContain('gpt-image-1.5')

    const gptAllModOptions = getSampleModelOptions({
      modality: 'all',
      family: 'gpt',
      sampleModelsMap: {
        'llm:gpt': 'gpt-5.4',
        'embedding:all': 'text-embedding-3-large',
        'rerank:all': 'BAAI/bge-reranker-v2-m3',
      },
      userModels: [
        'o3-mini-2025-01-31-medium',
        'gpt-6.1-sol',
        'gpt-5.6-luna-2026-07-09',
        'gpt-6-astra',
      ],
    })
    expect(gptAllModOptions).not.toContain('BAAI/bge-reranker-v2-m3')
    expect(gptAllModOptions.slice(0, 3)).toEqual([
      'gpt-5.4',
      'gpt-6-astra',
      'gpt-6.1-sol',
    ])
  })
})
