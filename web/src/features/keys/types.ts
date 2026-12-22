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
import { z } from 'zod'

// ============================================================================
// Key Selection BFF Types & Schemas (v2.4)
// ============================================================================

export type KeySelectionMode = 'routed' | 'direct'

export type KeySelectionModality =
  | 'all'
  | 'llm'
  | 'image'
  | 'video'
  | 'audio'
  | 'embedding'
  | 'rerank'
  | 'other'

export type KeySelectionFamily =
  | 'all'
  | 'gpt'
  | 'claude'
  | 'gemini'
  | 'grok'
  | 'glm'
  | 'deepseek'
  | 'kimi'
  | 'qwen'
  | 'other'

export type KeySelectionTierFamily = 'gpt' | 'claude' | 'grok'

export type KeySelectionClipReason =
  | 'clipped_by_max_rate'
  | 'clipped_by_tier'
  | 'clipped_by_quality_gate'
  | 'clipped_by_pool_cap'

export const selectionScopeSchema = z.object({
  mode: z.enum(['routed', 'direct']).optional(),
  modality: z.string().optional(),
  family: z.string().optional(),
  display_tier: z.string().nullish(),
  max_rate: z.number().nullish(),
  quality_gate: z.boolean().optional(),
})

export type SelectionScope = z.infer<typeof selectionScopeSchema>

// ============================================================================
// API Key Schema & Types
// ============================================================================

export const apiKeySchema = z.object({
  id: z.number(),
  name: z.string(),
  key: z.string(),
  status: z.number(), // 1: enabled, 2: disabled, 3: expired, 4: exhausted
  remain_quota: z.number(),
  used_quota: z.number(),
  unlimited_quota: z.boolean(),
  expired_time: z.number(), // -1 for never expires
  created_time: z.number(),
  accessed_time: z.number(),
  group: z.string().nullish().default(''),
  auto_groups: z.array(z.string()).nullish().default(null),
  cross_group_retry: z
    .preprocess((v) => {
      if (v === 1) return true
      if (v === 0) return false
      return v
    }, z.boolean())
    .optional()
    .default(false),
  model_limits_enabled: z.boolean(),
  model_limits: z.string().nullish().default(''),
  allow_ips: z.string().nullish().default(''),
  allow_user_quota_query: z.boolean().optional().default(false),
  selection_scope: selectionScopeSchema.nullish(),
})

export type ApiKey = z.infer<typeof apiKeySchema>

// ============================================================================
// API Request/Response Types
// ============================================================================

export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export interface GetApiKeysParams {
  p?: number
  size?: number
}

export interface GetApiKeysResponse {
  success: boolean
  message?: string
  data?: {
    items: ApiKey[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchApiKeysParams {
  keyword?: string
  token?: string
  p?: number
  size?: number
}

export interface ApiKeyFormData {
  name: string
  remain_quota: number
  expired_time: number
  unlimited_quota: boolean
  model_limits_enabled: boolean
  model_limits: string
  allow_ips: string
  allow_user_quota_query: boolean
  group: string
  auto_groups: string[]
  cross_group_retry: boolean
  selection_scope?: SelectionScope
}

export interface KeySelectionGroupCapability {
  id: string
  label: string
  mode: KeySelectionMode
  status: 'open' | 'coming_soon'
}

export interface KeySelectionCapabilities {
  groups: KeySelectionGroupCapability[]
  tier_calibration_ready: boolean
  tier_calibration_notice: string
  default_markup: number
  sample_models: Record<string, string>
  official_prices_ready: boolean
  direct_models?: Record<string, string[]>
}

export interface RatePreviewRequest {
  group: string
  modality: KeySelectionModality
  family: KeySelectionFamily
  display_tier?: string
  max_rate?: number | null
  quality_gate?: boolean
  sample_model: string
  include_price_quote?: boolean
}

export interface OfficialPricePer1M {
  input_usd: number
  output_usd: number
}

export interface DirectChannelPreview {
  group?: string
  mode?: string
  pricing_source?: string | null
  quota_type?: number | null
  input_usd_per_1m?: number | null
  output_usd_per_1m?: number | null
  per_request_usd?: number | null
  equivalent_rate?: number | null
  models?: string[]
}

export interface RatePreviewResponse {
  status: 'available' | 'degraded' | 'unavailable'
  estimated_rate: number | null
  jump_rate: number | null
  display_low: string | null
  display_high: string | null
  has_backup: boolean
  clip_reasons: string[]
  snapshot_version: string
  official_price_per_1m: OfficialPricePer1M | null
  direct_channel_preview?: DirectChannelPreview | null
}

export interface TokenAutoGroupsConfig {
  groups: string[]
  max_count: number
}

// ============================================================================
// Dialog Types
// ============================================================================

export type ApiKeysDialogType =
  | 'create'
  | 'update'
  | 'delete'
  | 'batch-delete'
  | 'cc-switch'
