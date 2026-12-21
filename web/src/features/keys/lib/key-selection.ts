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
import type {
  DirectChannelPreview,
  KeySelectionCapabilities,
  KeySelectionClipReason,
  KeySelectionFamily,
  KeySelectionGroupCapability,
  KeySelectionModality,
  KeySelectionMode,
  KeySelectionTierFamily,
  OfficialPricePer1M,
  RatePreviewResponse,
  SelectionScope,
} from '../types'

// ============================================================================
// Constants (Aligned with website/catalog/display_tier.py & catalog-domain.js)
// ============================================================================

export const DEFAULT_RETAIL_MARKUP = 1.1

export const KEY_SELECTION_MODALITIES = [
  'all',
  'llm',
  'image',
  'video',
  'audio',
  'embedding',
  'rerank',
  'other',
] as const satisfies readonly KeySelectionModality[]

export const MODALITY_OPTIONS: ReadonlyArray<{
  id: KeySelectionModality
  labelKey: string
}> = [
  { id: 'all', labelKey: 'zz.modality.all' },
  { id: 'llm', labelKey: 'zz.modality.llm' },
  { id: 'image', labelKey: 'zz.modality.image' },
  { id: 'video', labelKey: 'zz.modality.video' },
  { id: 'audio', labelKey: 'zz.modality.audio' },
  { id: 'embedding', labelKey: 'zz.modality.embedding' },
  { id: 'rerank', labelKey: 'zz.modality.rerank' },
  { id: 'other', labelKey: 'zz.modality.other' },
]

export const KEY_SELECTION_FAMILIES = [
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
] as const satisfies readonly KeySelectionFamily[]

export const FAMILY_OPTIONS: ReadonlyArray<{
  id: KeySelectionFamily
  labelKey: string
}> = [
  { id: 'all', labelKey: 'All Families' },
  { id: 'gpt', labelKey: 'GPT' },
  { id: 'claude', labelKey: 'Claude' },
  { id: 'gemini', labelKey: 'Gemini' },
  { id: 'grok', labelKey: 'Grok' },
  { id: 'glm', labelKey: 'GLM' },
  { id: 'deepseek', labelKey: 'DeepSeek' },
  { id: 'kimi', labelKey: 'Kimi' },
  { id: 'qwen', labelKey: 'Qwen' },
  { id: 'other', labelKey: 'zz.family.other' },
]

export const TIER_FAMILIES = [
  'gpt',
  'claude',
  'grok',
] as const satisfies readonly KeySelectionTierFamily[]

// Never include "unknown" in selectable display tiers.
export const FAMILY_TIERS: Record<KeySelectionTierFamily, readonly string[]> = {
  gpt: ['gpt-plus', 'gpt-pro', 'gpt-fullblood', 'gpt-official'],
  claude: ['claude-kiro', 'claude-cursor', 'claude-max', 'claude-official'],
  grok: [
    'grok-free',
    'grok-cursor',
    'grok-super',
    'grok-heavy',
    'grok-official',
  ],
}

export interface DisplayTierMeta {
  id: string
  family: KeySelectionTierFamily
  labelKey: string
  descriptionKey: string
  badge?: string
  warning?: boolean
}

export const DISPLAY_TIER_CONFIG: Readonly<Record<string, DisplayTierMeta>> = {
  'gpt-plus': {
    id: 'gpt-plus',
    family: 'gpt',
    labelKey: 'Plus / Shared Pool',
    descriptionKey: 'Low-cost shared or promo pool for non-critical tasks',
  },
  'gpt-pro': {
    id: 'gpt-pro',
    family: 'gpt',
    labelKey: 'Standard Pro',
    descriptionKey: 'Primary daily coding pool with low latency and high value',
  },
  'gpt-fullblood': {
    id: 'gpt-fullblood',
    family: 'gpt',
    labelKey: 'Fullblood (Anti-Downgrade)',
    descriptionKey:
      'Strict concurrency control and anti-downgrade protection for deep reasoning',
    badge: '⭐',
  },
  'gpt-official': {
    id: 'gpt-official',
    family: 'gpt',
    labelKey: 'Official / Dedicated',
    descriptionKey: 'Enterprise quota or official native API key channels',
  },
  'claude-kiro': {
    id: 'claude-kiro',
    family: 'claude',
    labelKey: 'Kiro Cache',
    descriptionKey:
      'Prompt-cache optimized pool with strong long-context value',
    badge: '⭐',
  },
  'claude-cursor': {
    id: 'claude-cursor',
    family: 'claude',
    labelKey: 'Cursor Optimized',
    descriptionKey: 'Tailored for high-frequency IDE completion workflows',
  },
  'claude-max': {
    id: 'claude-max',
    family: 'claude',
    labelKey: 'CC Max Fullblood',
    descriptionKey:
      'Full-capability Pro/Team pool supporting extended thinking and Claude Code CLI',
    badge: '⭐',
  },
  'claude-official': {
    id: 'claude-official',
    family: 'claude',
    labelKey: 'Official / Cloud Dedicated',
    descriptionKey: 'AWS Bedrock, GCP Vertex, or native Anthropic channels',
  },
  'grok-free': {
    id: 'grok-free',
    family: 'grok',
    labelKey: 'Free Tier',
    descriptionKey: 'Free quota pool suitable for lightweight testing',
  },
  'grok-cursor': {
    id: 'grok-cursor',
    family: 'grok',
    labelKey: 'Cursor Optimized',
    descriptionKey: 'Optimized for Cursor IDE code completion',
  },
  'grok-super': {
    id: 'grok-super',
    family: 'grok',
    labelKey: 'Super Tier',
    descriptionKey:
      'Multimodal consumer pool; reasoning depth is weaker than Heavy tier',
    badge: '⚠️',
    warning: true,
  },
  'grok-heavy': {
    id: 'grok-heavy',
    family: 'grok',
    labelKey: 'Heavy Tier',
    descriptionKey:
      'Reasoning-focused pool built for demanding engineering workloads',
    badge: '🔥',
  },
  'grok-official': {
    id: 'grok-official',
    family: 'grok',
    labelKey: 'Official / Direct',
    descriptionKey: 'xAI commercial API key or enterprise high-SLA channel',
  },
}

const AVAILABLE_FAMILIES_BY_MODALITY: Readonly<
  Record<KeySelectionModality, readonly KeySelectionFamily[]>
> = {
  all: KEY_SELECTION_FAMILIES,
  llm: KEY_SELECTION_FAMILIES,
  image: ['all', 'gpt', 'gemini', 'glm', 'other'],
  video: ['all', 'gpt', 'gemini', 'qwen', 'other'],
  audio: ['all', 'gpt', 'other'],
  embedding: ['all', 'gpt', 'other'],
  rerank: ['all', 'other'],
  other: ['all', 'gpt', 'other'],
}

export const DEFAULT_SAMPLE_MODELS: Readonly<Record<string, string>> = {
  'llm:gpt': 'gpt-5.4',
  'llm:claude': 'claude-sonnet-4-6',
  'llm:gemini': 'gemini-3.1-pro',
  'llm:grok': 'grok-4.20-reasoning',
  'llm:glm': 'glm-4.7',
  'llm:deepseek': 'deepseek-v3.2',
  'llm:kimi': 'kimi-k2',
  'llm:qwen': 'qwen3-max',
  'llm:other': 'gpt-5.4',
  'llm:all': 'gpt-5.4',
  'image:gpt': 'gpt-image-1',
  'image:gemini': 'imagen-4',
  'image:glm': 'cogview-4',
  'image:other': 'flux-pro-1.1',
  'image:all': 'gpt-image-1',
  'video:gpt': 'sora-2',
  'video:gemini': 'veo-3',
  'video:qwen': 'wan2.6-video',
  'video:other': 'kling-v2',
  'video:all': 'sora-2',
  'audio:gpt': 'gpt-4o-realtime',
  'audio:other': 'whisper-large-v3',
  'audio:all': 'gpt-4o-realtime',
  'embedding:gpt': 'text-embedding-3-large',
  'embedding:other': 'bge-m3',
  'embedding:all': 'text-embedding-3-large',
  'rerank:other': 'bge-reranker-v2-m3',
  'rerank:all': 'bge-reranker-v2-m3',
  'other:gpt': 'omni-moderation-latest',
  'other:other': 'omni-moderation-latest',
  'other:all': 'omni-moderation-latest',
  'all:all': 'gpt-5.4',
}

export const KEY_SELECTION_CAPABILITIES_STORAGE_KEY =
  'zz:key-selection:capabilities:v1'

export const DEFAULT_KEY_SELECTION_CAPABILITIES: KeySelectionCapabilities = {
  groups: [
    { id: 'route-cost', label: '经济', mode: 'routed', status: 'open' },
    {
      id: 'route-cache',
      label: '长任务',
      mode: 'routed',
      status: 'coming_soon',
    },
    { id: 'route-fast', label: '极速', mode: 'routed', status: 'coming_soon' },
    { id: 'baidu', label: '百度直连', mode: 'direct', status: 'open' },
  ],
  tier_calibration_ready: false,
  tier_calibration_notice: '分类准确率待校准',
  default_markup: 1.0,
  sample_models: { ...DEFAULT_SAMPLE_MODELS },
  official_prices_ready: true,
  direct_models: {},
}

function isValidCachedCapabilities(
  value: unknown
): value is KeySelectionCapabilities {
  if (!value || typeof value !== 'object') return false
  const record = value as Record<string, unknown>
  if (
    !Array.isArray(record.groups) ||
    record.groups.length === 0 ||
    typeof record.tier_calibration_ready !== 'boolean'
  ) {
    return false
  }
  return record.groups.every(
    (item) =>
      Boolean(item) &&
      typeof item === 'object' &&
      typeof (item as Record<string, unknown>).id === 'string' &&
      typeof (item as Record<string, unknown>).label === 'string' &&
      ((item as Record<string, unknown>).mode === 'routed' ||
        (item as Record<string, unknown>).mode === 'direct') &&
      ((item as Record<string, unknown>).status === 'open' ||
        (item as Record<string, unknown>).status === 'coming_soon')
  )
}

export function readCachedKeySelectionCapabilities(): KeySelectionCapabilities | null {
  try {
    if (typeof window === 'undefined' || !window.localStorage) return null
    const raw = window.localStorage.getItem(
      KEY_SELECTION_CAPABILITIES_STORAGE_KEY
    )
    if (!raw) return null
    const parsed: unknown = JSON.parse(raw)
    return isValidCachedCapabilities(parsed) ? parsed : null
  } catch {
    return null
  }
}

export function writeCachedKeySelectionCapabilities(
  caps: KeySelectionCapabilities
): void {
  if (!isValidCachedCapabilities(caps)) return
  try {
    if (typeof window === 'undefined' || !window.localStorage) return
    window.localStorage.setItem(
      KEY_SELECTION_CAPABILITIES_STORAGE_KEY,
      JSON.stringify(caps)
    )
  } catch {
    // Ignore storage quota or privacy-mode errors.
  }
}

// ============================================================================
// Quick Entry Cards & Presets
// ============================================================================

export type QuickCardId = 'codex' | 'claude' | 'dsh'

export interface QuickPresetOption {
  id: string
  cardId: QuickCardId
  labelKey: string
  subtitleKey: string
  autoPrefix: string
  group: string
  mode: KeySelectionMode
  modality: KeySelectionModality
  family: KeySelectionFamily
  displayTier: string
  qualityGate: boolean
  maxRate: number | null
  sampleModel: string
  requiresTierCalibration: boolean
}

export interface QuickEntryCard {
  id: QuickCardId
  title: string
  subtitleKey: string
  isDirect: boolean
  options: readonly QuickPresetOption[]
}

export const STRATEGY_DESC_KEYS: Readonly<Record<string, string>> = {
  'route-cost': 'zz.strategyDescCost',
  'route-cache': 'zz.strategyDescCache',
  'route-fast': 'zz.strategyDescFast',
  baidu: 'zz.strategyDescBaidu',
}

export const QUICK_ENTRY_CARDS: readonly QuickEntryCard[] = [
  {
    id: 'codex',
    title: 'Codex',
    subtitleKey: 'GPT / Coding & General Reasoning',
    isDirect: false,
    options: [
      {
        id: 'codex-value',
        cardId: 'codex',
        labelKey: 'zz.codexValueTitle',
        subtitleKey: 'zz.codexValueDesc',
        autoPrefix: 'codex-value',
        group: 'route-cost',
        mode: 'routed',
        modality: 'llm',
        family: 'gpt',
        displayTier: '',
        qualityGate: true,
        maxRate: null,
        sampleModel: 'gpt-5.4',
        requiresTierCalibration: false,
      },
      {
        id: 'codex-quality',
        cardId: 'codex',
        labelKey: 'zz.codexQualityTitle',
        subtitleKey: 'zz.codexQualityDesc',
        autoPrefix: 'codex-fullblood',
        group: 'route-cost',
        mode: 'routed',
        modality: 'llm',
        family: 'gpt',
        displayTier: 'gpt-fullblood',
        qualityGate: true,
        maxRate: null,
        sampleModel: 'gpt-5.4',
        requiresTierCalibration: true,
      },
      {
        id: 'codex-cost',
        cardId: 'codex',
        labelKey: 'zz.codexCostTitle',
        subtitleKey: 'zz.codexCostDesc',
        autoPrefix: 'codex-cost',
        group: 'route-cost',
        mode: 'routed',
        modality: 'llm',
        family: 'gpt',
        displayTier: '',
        qualityGate: false,
        maxRate: null,
        sampleModel: 'gpt-5.4',
        requiresTierCalibration: false,
      },
    ],
  },
  {
    id: 'claude',
    title: 'Claude',
    subtitleKey: 'Claude Code / Long-Context Coding',
    isDirect: false,
    options: [
      {
        id: 'claude-value',
        cardId: 'claude',
        labelKey: 'zz.claudeValueTitle',
        subtitleKey: 'zz.claudeValueDesc',
        autoPrefix: 'claude-value',
        group: 'route-cost',
        mode: 'routed',
        modality: 'llm',
        family: 'claude',
        displayTier: '',
        qualityGate: true,
        maxRate: null,
        sampleModel: 'claude-sonnet-4-6',
        requiresTierCalibration: false,
      },
      {
        id: 'claude-quality',
        cardId: 'claude',
        labelKey: 'zz.claudeQualityTitle',
        subtitleKey: 'zz.claudeQualityDesc',
        autoPrefix: 'claude-max',
        group: 'route-cost',
        mode: 'routed',
        modality: 'llm',
        family: 'claude',
        displayTier: 'claude-max',
        qualityGate: true,
        maxRate: null,
        sampleModel: 'claude-sonnet-4-6',
        requiresTierCalibration: true,
      },
      {
        id: 'claude-cost',
        cardId: 'claude',
        labelKey: 'zz.claudeCostTitle',
        subtitleKey: 'zz.claudeCostDesc',
        autoPrefix: 'claude-cost',
        group: 'route-cost',
        mode: 'routed',
        modality: 'llm',
        family: 'claude',
        displayTier: '',
        qualityGate: false,
        maxRate: null,
        sampleModel: 'claude-sonnet-4-6',
        requiresTierCalibration: false,
      },
    ],
  },
  {
    id: 'dsh',
    title: 'DSH',
    subtitleKey: 'DeepSeek Direct Channel',
    isDirect: true,
    options: [
      {
        id: 'dsh-deepseek',
        cardId: 'dsh',
        labelKey: 'DeepSeek Latest',
        subtitleKey: 'zz.dshOptionDesc',
        autoPrefix: 'dsh-deepseek',
        group: 'baidu',
        mode: 'direct',
        modality: 'llm',
        family: 'deepseek',
        displayTier: '',
        qualityGate: false,
        maxRate: null,
        sampleModel: 'deepseek-v3.2',
        requiresTierCalibration: false,
      },
    ],
  },
]

export const QUICK_PRESET_OPTIONS: readonly QuickPresetOption[] =
  QUICK_ENTRY_CARDS.flatMap((card) => card.options)

// ============================================================================
// Pure Domain Helpers
// ============================================================================

export function isTierFamily(family: string): family is KeySelectionTierFamily {
  return family === 'gpt' || family === 'claude' || family === 'grok'
}

export function normalizeModality(value?: string | null): KeySelectionModality {
  const raw = (value ?? '').trim().toLowerCase()
  if (raw === 'audio_realtime') return 'audio'
  if ((KEY_SELECTION_MODALITIES as readonly string[]).includes(raw)) {
    return raw as KeySelectionModality
  }
  return 'all'
}

export function normalizeFamily(value?: string | null): KeySelectionFamily {
  const raw = (value ?? '').trim().toLowerCase()
  if ((KEY_SELECTION_FAMILIES as readonly string[]).includes(raw)) {
    return raw as KeySelectionFamily
  }
  return 'all'
}

export function getAvailableFamiliesForModality(
  modality: KeySelectionModality
): readonly KeySelectionFamily[] {
  return AVAILABLE_FAMILIES_BY_MODALITY[modality] ?? KEY_SELECTION_FAMILIES
}

export function getAllowedTierFamily(params: {
  modality: KeySelectionModality
  family: KeySelectionFamily
}): KeySelectionTierFamily | null {
  if (params.modality !== 'all' && params.modality !== 'llm') {
    return null
  }
  if (isTierFamily(params.family)) {
    return params.family
  }
  return null
}

export function isValidDisplayTier(
  tier: string,
  family?: KeySelectionFamily,
  modality?: KeySelectionModality
): boolean {
  if (!tier || tier === 'unknown') return false
  const meta = DISPLAY_TIER_CONFIG[tier]
  if (!meta) return false
  if (modality && modality !== 'all' && modality !== 'llm') return false
  if (family && family !== 'all' && meta.family !== family) return false
  return true
}

export function isDirectCapabilityGroup(
  group: string,
  groups?: readonly KeySelectionGroupCapability[]
): boolean {
  if (!group) return false
  const found = groups?.find((item) => item.id === group)
  if (found) return found.mode === 'direct'
  return group === 'baidu'
}

export function getDirectModelOptions(
  group: string,
  capabilities?: KeySelectionCapabilities | null,
  preview?: RatePreviewResponse | null
): string[] {
  if (!group) return []
  const result: string[] = []
  const seen = new Set<string>()
  const pushUnique = (model: string | undefined) => {
    const trimmed = model?.trim()
    if (!trimmed || seen.has(trimmed)) return
    seen.add(trimmed)
    result.push(trimmed)
  }

  const directPreview = preview?.direct_channel_preview
  const previewMatchesGroup =
    !directPreview?.group || directPreview.group === group
  if (previewMatchesGroup && Array.isArray(directPreview?.models)) {
    for (const model of directPreview.models) {
      pushUnique(model)
    }
  }

  const capabilityModels = capabilities?.direct_models?.[group]
  if (Array.isArray(capabilityModels)) {
    for (const model of capabilityModels) {
      pushUnique(model)
    }
  }

  return result
}

export function hasValidDirectManualPrice(
  directPreview: DirectChannelPreview | null | undefined
): boolean {
  if (!directPreview) return false
  if (directPreview.quota_type === 1) {
    return (
      typeof directPreview.per_request_usd === 'number' &&
      Number.isFinite(directPreview.per_request_usd) &&
      directPreview.per_request_usd > 0
    )
  }
  return (
    typeof directPreview.input_usd_per_1m === 'number' &&
    Number.isFinite(directPreview.input_usd_per_1m) &&
    directPreview.input_usd_per_1m > 0 &&
    typeof directPreview.output_usd_per_1m === 'number' &&
    Number.isFinite(directPreview.output_usd_per_1m) &&
    directPreview.output_usd_per_1m >= 0
  )
}

export function pickSampleModel(params: {
  modality: KeySelectionModality
  family: KeySelectionFamily
  customModels?: readonly string[]
  sampleModelsMap?: Readonly<Record<string, string>>
}): string {
  if (params.customModels && params.customModels.length > 0) {
    const first = params.customModels[0]?.trim()
    if (first) return first
  }

  const map = params.sampleModelsMap ?? {}
  const exactKey = `${params.modality}:${params.family}`
  if (map[exactKey]) return map[exactKey]

  const llmFamilyKey = `llm:${params.family}`
  if (
    (params.modality === 'all' || params.modality === 'llm') &&
    params.family !== 'all' &&
    map[llmFamilyKey]
  ) {
    return map[llmFamilyKey]
  }

  const modAllKey = `${params.modality}:all`
  if (map[modAllKey]) return map[modAllKey]

  if (DEFAULT_SAMPLE_MODELS[exactKey]) return DEFAULT_SAMPLE_MODELS[exactKey]
  if (
    (params.modality === 'all' || params.modality === 'llm') &&
    params.family !== 'all' &&
    DEFAULT_SAMPLE_MODELS[llmFamilyKey]
  ) {
    return DEFAULT_SAMPLE_MODELS[llmFamilyKey]
  }
  if (DEFAULT_SAMPLE_MODELS[modAllKey]) return DEFAULT_SAMPLE_MODELS[modAllKey]

  return DEFAULT_SAMPLE_MODELS['all:all']
}

function _stripModelForClassification(model: string): string {
  let norm = model.trim().toLowerCase()
  const slashIdx = norm.indexOf('/')
  if (slashIdx > 0 && !norm.startsWith('baai/')) {
    norm = norm.slice(slashIdx + 1)
  }
  return norm.replace(/-(?:cost|quality|cache|fast)$/, '')
}

export function inferSampleModelModality(model: string): KeySelectionModality {
  const norm = _stripModelForClassification(model)
  if (!norm) return 'other'
  if (/(?:^|[^a-z0-9])rerank(?:er)?(?:$|[^a-z0-9])/.test(norm)) return 'rerank'
  if (/(?:^|[^a-z0-9])embed(?:ding|dings)?(?:$|[^a-z0-9])/.test(norm)) {
    return 'embedding'
  }
  if (
    /(?:^|[^a-z0-9])(?:videos?|sora|veo|wan2|kling|runway|luma|pika|vidu|hailuo|cogvideo|seedance)(?:$|[^a-z0-9])/.test(
      norm
    )
  ) {
    return 'video'
  }
  if (
    /(?:^|[^a-z0-9])(?:images?|dall-?e?|flux|midjourney|mj|sdxl|stable-diffusion|cogview|ideogram|recraft|imagen|imagine|kolors|seedream|jimeng)(?:$|[^a-z0-9])/.test(
      norm
    )
  ) {
    return 'image'
  }
  if (
    /(?:^|[^a-z0-9])(?:realtime|audios?|tts|whisper|transcribe|diarize|speech|voice|asr)(?:$|[^a-z0-9])/.test(
      norm
    )
  ) {
    return 'audio'
  }
  if (/(?:^|[^a-z0-9])(?:moderation|search)(?:$|[^a-z0-9])/.test(norm)) {
    return 'other'
  }
  return 'llm'
}

export function inferSampleModelFamily(model: string): KeySelectionFamily {
  const norm = _stripModelForClassification(model).replace(/-mock$/, '')
  if (!norm) return 'other'
  if (
    norm.startsWith('gpt-') ||
    norm.startsWith('chatgpt-') ||
    norm === 'chatgpt' ||
    /^gpt4(?:o|$|[-_.])/.test(norm) ||
    /^gpt3\.?5(?:-|$|_|\.)/.test(norm) ||
    /^o(?:1|3|4)(?:$|[-_.*])/.test(norm) ||
    norm.startsWith('sora') ||
    norm.startsWith('dall-e')
  ) {
    return 'gpt'
  }
  if (norm === 'claude' || norm.startsWith('claude-')) return 'claude'
  if (
    norm === 'gemini' ||
    norm.startsWith('gemini-') ||
    norm.startsWith('imagen') ||
    norm.startsWith('veo')
  ) {
    return 'gemini'
  }
  if (norm === 'grok' || norm.startsWith('grok-')) return 'grok'
  if (norm === 'glm' || norm.startsWith('glm-') || norm.startsWith('cogview')) {
    return 'glm'
  }
  if (norm === 'deepseek' || norm.startsWith('deepseek-')) return 'deepseek'
  if (
    norm === 'kimi' ||
    norm.startsWith('kimi-') ||
    norm.startsWith('moonshot')
  ) {
    return 'kimi'
  }
  if (norm === 'qwen' || norm.startsWith('qwen') || norm.startsWith('wan2')) {
    return 'qwen'
  }
  return 'other'
}

const _FLAGSHIP_MODEL_PATTERNS: ReadonlyArray<RegExp> = [
  /^gpt-6\b/,
  /^gpt-6\./,
  /^gpt-5\b/,
  /^gpt-5\./,
  /^claude-sonnet-4/,
  /^claude-opus-4/,
  /^gemini-3/,
  /^gemini-2\.5/,
  /^grok-4/,
  /^deepseek-v/,
  /^glm-5/,
  /^glm-4\.7/,
  /^kimi-k2/,
  /^qwen3/,
]

function _sampleModelSortScore(model: string): number {
  const low = _stripModelForClassification(model)
  let score = 0
  if (/-202\d{1}-/.test(low) || /-\d{4,}$/.test(low)) score += 100
  if (/-(?:compact|all|preview|thinking|high|low|medium)$/.test(low)) {
    score += 40
  }
  if (low.includes('*')) score += 200
  const famRank = _FLAGSHIP_MODEL_PATTERNS.findIndex((re) => re.test(low))
  score += famRank >= 0 ? famRank : 50
  return score
}

export function getSampleModelOptions(params: {
  modality: KeySelectionModality
  family: KeySelectionFamily
  sampleModelsMap?: Readonly<Record<string, string>>
  userModels?: readonly string[]
}): string[] {
  const MAX_OPTIONS = 32
  const result: string[] = []
  const seen = new Set<string>()
  const pushUnique = (model: string | undefined) => {
    if (result.length >= MAX_OPTIONS) return
    const trimmed = model?.trim()
    if (!trimmed || seen.has(trimmed)) return
    seen.add(trimmed)
    result.push(trimmed)
  }

  pushUnique(
    pickSampleModel({
      modality: params.modality,
      family: params.family,
      sampleModelsMap: params.sampleModelsMap,
    })
  )

  for (const [key, model] of Object.entries(params.sampleModelsMap ?? {})) {
    const [kMod, kFam] = key.split(':')
    const matchesMod =
      params.modality === 'all' || kMod === params.modality || kMod === 'all'
    const matchesFam = params.family === 'all' || kFam === params.family
    if (matchesMod && matchesFam) {
      pushUnique(model)
    }
  }

  const matchedLiveNonMock: string[] = []
  const matchedLiveMock: string[] = []
  for (const rawModel of params.userModels ?? []) {
    const m = rawModel.trim()
    if (!m) continue
    if (
      params.modality !== 'all' &&
      inferSampleModelModality(m) !== params.modality
    ) {
      continue
    }
    if (
      params.family !== 'all' &&
      inferSampleModelFamily(m) !== params.family
    ) {
      continue
    }
    if (m.toLowerCase().endsWith('-mock')) {
      matchedLiveMock.push(m)
    } else {
      matchedLiveNonMock.push(m)
    }
  }

  matchedLiveNonMock.sort((a, b) => {
    const diff = _sampleModelSortScore(a) - _sampleModelSortScore(b)
    return diff !== 0 ? diff : a.localeCompare(b)
  })

  for (const m of matchedLiveNonMock) {
    if (result.length >= MAX_OPTIONS) break
    pushUnique(m)
  }
  for (const m of matchedLiveMock) {
    if (result.length >= MAX_OPTIONS) break
    pushUnique(m)
  }

  if (
    matchedLiveNonMock.length + matchedLiveMock.length === 0 ||
    result.length < 6
  ) {
    for (const [key, model] of Object.entries(DEFAULT_SAMPLE_MODELS)) {
      if (result.length >= MAX_OPTIONS) break
      const [kMod, kFam] = key.split(':')
      const matchesMod =
        params.modality === 'all' || kMod === params.modality || kMod === 'all'
      const matchesFam = params.family === 'all' || kFam === params.family
      if (matchesMod && matchesFam) {
        pushUnique(model)
      }
    }
  }

  return result
}

/**
 * Format a single retail multiplier: <= 1 -> 2 decimals, > 1 -> 1 decimal.
 */
export function formatRetailRate(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '--'
  const decimals = value <= 1 ? 2 : 1
  const scaled = Number(`${value}e${decimals}`)
  const rounded = Number.isFinite(scaled)
    ? Number(`${Math.round(scaled)}e-${decimals}`)
    : Math.round(value * 10 ** decimals) / 10 ** decimals
  return rounded.toFixed(decimals)
}

export interface FormattedRetailRange {
  low: string
  high: string
  text: string
  collapsed: boolean
}

/**
 * Computes [fmt(E), fmt(E_jump * markup)] (default markup = 1.1), collapsing
 * into a single value if both formatted bounds are equal.
 */
export function formatRetailRange(
  estimatedRate: number | null,
  jumpRate: number | null,
  markup = DEFAULT_RETAIL_MARKUP
): FormattedRetailRange | null {
  if (
    estimatedRate == null ||
    !Number.isFinite(estimatedRate) ||
    estimatedRate < 0
  ) {
    return null
  }
  const effectiveJump =
    jumpRate != null && Number.isFinite(jumpRate) && jumpRate >= 0
      ? jumpRate
      : estimatedRate
  const low = formatRetailRate(estimatedRate)
  const high = formatRetailRate(effectiveJump * markup)
  const collapsed = low === high
  return {
    low,
    high,
    collapsed,
    text: collapsed ? `${low}x` : `${low}x – ${high}x`,
  }
}

export function formatPreviewBand(
  preview: Pick<
    RatePreviewResponse,
    'estimated_rate' | 'jump_rate' | 'display_low' | 'display_high'
  > | null,
  markup = DEFAULT_RETAIL_MARKUP
): FormattedRetailRange | null {
  if (!preview) return null
  if (preview.display_low && preview.display_high) {
    const collapsed = preview.display_low === preview.display_high
    return {
      low: preview.display_low,
      high: preview.display_high,
      collapsed,
      text: collapsed
        ? `${preview.display_low}x`
        : `${preview.display_low}x – ${preview.display_high}x`,
    }
  }
  return formatRetailRange(preview.estimated_rate, preview.jump_rate, markup)
}

function formatCreditPriceNumber(value: number): string {
  if (value === 0) return '0.00'
  if (value < 0.01) return value.toFixed(4)
  return value.toFixed(2)
}

export function formatUsdPrice(value: number): string {
  if (!Number.isFinite(value) || value < 0) return '--'
  return `${formatCreditPriceNumber(value)} 积分`
}

function formatUsdBoundPair(low: number, high: number): string {
  if (!Number.isFinite(low) || low < 0 || !Number.isFinite(high) || high < 0) {
    return `${formatUsdPrice(low)} – ${formatUsdPrice(high)}`
  }
  const lowNum = formatCreditPriceNumber(low)
  const highNum = formatCreditPriceNumber(high)
  return lowNum === highNum ? `${lowNum} 积分` : `${lowNum} – ${highNum} 积分`
}

export function convertOfficialPriceRange(
  officialPrice: OfficialPricePer1M | null | undefined,
  lowRate: number | null,
  highRate: number | null
): { inputRange: string; outputRange: string } | null {
  if (
    !officialPrice ||
    lowRate == null ||
    highRate == null ||
    !Number.isFinite(lowRate) ||
    !Number.isFinite(highRate)
  ) {
    return null
  }
  return {
    inputRange: formatUsdBoundPair(
      officialPrice.input_usd * lowRate,
      officialPrice.input_usd * highRate
    ),
    outputRange: formatUsdBoundPair(
      officialPrice.output_usd * lowRate,
      officialPrice.output_usd * highRate
    ),
  }
}

export function convertOfficialPriceAtRate(
  officialPrice: OfficialPricePer1M | null | undefined,
  rate: number | null
): { inputPrice: string; outputPrice: string } | null {
  if (!officialPrice || rate == null || !Number.isFinite(rate) || rate <= 0) {
    return null
  }
  return {
    inputPrice: formatUsdPrice(officialPrice.input_usd * rate),
    outputPrice: formatUsdPrice(officialPrice.output_usd * rate),
  }
}

export function parseClipReasons(clipReasons: readonly string[] | undefined): {
  clippedByMaxRate: boolean
  clippedByTier: boolean
  clippedByQualityGate: boolean
  clippedByPoolCap: boolean
  unknownReasons: string[]
} {
  const known = new Set<KeySelectionClipReason>([
    'clipped_by_max_rate',
    'clipped_by_tier',
    'clipped_by_quality_gate',
    'clipped_by_pool_cap',
  ])
  const list = clipReasons ?? []
  return {
    clippedByMaxRate: list.includes('clipped_by_max_rate'),
    clippedByTier: list.includes('clipped_by_tier'),
    clippedByQualityGate: list.includes('clipped_by_quality_gate'),
    clippedByPoolCap: list.includes('clipped_by_pool_cap'),
    unknownReasons: list.filter(
      (reason) => !known.has(reason as KeySelectionClipReason)
    ),
  }
}

function sanitizeSegment(raw: string, fallback: string): string {
  const cleaned = raw
    .trim()
    .toLowerCase()
    .replaceAll(/[^a-z0-9-]+/g, '-')
    .replaceAll(/^-+|-+$/g, '')
  return cleaned || fallback
}

function randomShortCode(): string {
  const chars = 'abcdefghijklmnopqrstuvwxyz0123456789'
  let out = ''
  for (let i = 0; i < 4; i += 1) {
    out += chars[Math.floor(Math.random() * chars.length)]
  }
  return out
}

function normalizeShortCode(suffix?: string): string {
  if (!suffix) return randomShortCode()
  const cleaned = suffix
    .trim()
    .toLowerCase()
    .replaceAll(/[^a-z0-9]+/g, '')
    .slice(0, 4)
  return cleaned.length === 4 ? cleaned : cleaned.padEnd(4, '0')
}

/**
 * Auto-name generator `{prefix}-{tierOrStrategy}-{4char}` when name is blank.
 */
export function generateAutoKeyName(params: {
  group: string
  mode?: KeySelectionMode
  modality?: KeySelectionModality
  family?: KeySelectionFamily
  displayTier?: string
  qualityGate?: boolean
  activeOptionId?: string | null
  suffix?: string
}): string {
  const code = normalizeShortCode(params.suffix)

  if (params.activeOptionId) {
    const preset = QUICK_PRESET_OPTIONS.find(
      (opt) => opt.id === params.activeOptionId
    )
    if (preset) {
      return `${preset.autoPrefix}-${code}`
    }
  }

  if (params.group === 'baidu') {
    return `dsh-deepseek-${code}`
  }

  if (params.mode === 'direct') {
    return `${sanitizeSegment(params.group, 'direct')}-direct-${code}`
  }

  const family = params.family ?? 'all'
  const modality = params.modality ?? 'all'
  const displayTier = (params.displayTier ?? '').trim()

  let prefix = 'zz'
  if (family !== 'all') {
    prefix = family
  } else if (modality !== 'all') {
    prefix = modality
  }

  let tierOrStrategy = sanitizeSegment(
    params.group.replace(/^route-/, ''),
    'cost'
  )
  if (displayTier) {
    const stripped = displayTier.startsWith(`${prefix}-`)
      ? displayTier.slice(prefix.length + 1)
      : displayTier
    tierOrStrategy = sanitizeSegment(stripped, tierOrStrategy)
  } else if (params.qualityGate && tierOrStrategy === 'cost') {
    tierOrStrategy = 'quality'
  }

  return `${sanitizeSegment(prefix, 'zz')}-${tierOrStrategy}-${code}`
}

export function matchQuickPreset(params: {
  group: string
  qualityGate: boolean
  modality: KeySelectionModality
  family: KeySelectionFamily
  displayTier: string
  maxRate: string
  customModelsCount?: number
}): QuickPresetOption | null {
  if ((params.customModelsCount ?? 0) > 0) return null
  const trimmedMax = params.maxRate.trim()
  const numericMax = trimmedMax === '' ? null : Number(trimmedMax)

  for (const option of QUICK_PRESET_OPTIONS) {
    if (
      option.group === params.group &&
      option.qualityGate === params.qualityGate &&
      option.modality === params.modality &&
      option.family === params.family &&
      option.displayTier === params.displayTier &&
      option.maxRate === numericMax
    ) {
      return option
    }
  }
  return null
}

export function buildSelectionScopePayload(params: {
  group: string
  mode: KeySelectionMode
  modality: KeySelectionModality
  family: KeySelectionFamily
  displayTier: string
  maxRate: string
  qualityGate: boolean
  tierCalibrationReady: boolean
}): SelectionScope {
  if (params.mode === 'direct') {
    return {
      mode: 'direct',
      modality: params.modality === 'all' ? 'llm' : params.modality,
      family: params.family,
      display_tier: '',
      max_rate: null,
      quality_gate: false,
    }
  }

  const parsedMax =
    params.maxRate.trim() === '' ? null : Number.parseFloat(params.maxRate)
  const validMaxRate =
    parsedMax != null && Number.isFinite(parsedMax) && parsedMax > 0
      ? parsedMax
      : null

  const tier =
    params.tierCalibrationReady &&
    isValidDisplayTier(params.displayTier, params.family, params.modality)
      ? params.displayTier
      : ''

  return {
    mode: 'routed',
    modality: tier && params.modality === 'all' ? 'llm' : params.modality,
    family: params.family,
    display_tier: tier,
    max_rate: validMaxRate,
    quality_gate: params.qualityGate,
  }
}

export function hydrateSelectionState(params: {
  group: string
  selectionScope?: SelectionScope | null
  capabilities: KeySelectionCapabilities
}): {
  group: string
  mode: KeySelectionMode
  modality: KeySelectionModality
  family: KeySelectionFamily
  displayTier: string
  maxRate: string
  qualityGate: boolean
} {
  const openGroups = params.capabilities.groups.filter(
    (g) => g.status === 'open'
  )
  const matchedGroup = params.capabilities.groups.find(
    (g) => g.id === params.group && g.status === 'open'
  )
  const fallbackGroup =
    openGroups.find((g) => g.id === 'route-cost')?.id ??
    openGroups[0]?.id ??
    'route-cost'
  const effectiveGroup = matchedGroup ? matchedGroup.id : fallbackGroup
  const isDirect = isDirectCapabilityGroup(
    effectiveGroup,
    params.capabilities.groups
  )

  if (isDirect || params.selectionScope?.mode === 'direct') {
    const directModality = params.selectionScope?.modality
      ? normalizeModality(params.selectionScope.modality)
      : 'llm'
    const directFamily = params.selectionScope?.family
      ? normalizeFamily(params.selectionScope.family)
      : 'all'
    return {
      group: effectiveGroup,
      mode: 'direct',
      modality: directModality === 'all' ? 'llm' : directModality,
      family: directFamily,
      displayTier: '',
      maxRate: '',
      qualityGate: false,
    }
  }

  const modality = normalizeModality(params.selectionScope?.modality)
  const family = normalizeFamily(params.selectionScope?.family)
  const rawTier = (params.selectionScope?.display_tier ?? '').trim()
  const displayTier = isValidDisplayTier(rawTier, family, modality)
    ? rawTier
    : ''
  const rawMax = params.selectionScope?.max_rate
  const maxRate =
    typeof rawMax === 'number' && Number.isFinite(rawMax) && rawMax > 0
      ? String(rawMax)
      : ''

  return {
    group: effectiveGroup,
    mode: 'routed',
    modality,
    family,
    displayTier,
    maxRate,
    qualityGate: Boolean(params.selectionScope?.quality_gate),
  }
}

export function formatDesensitizedScopeTags(
  scope: SelectionScope | null | undefined
): string[] {
  if (!scope) return []
  const tags: string[] = []
  if (scope.mode === 'direct') {
    tags.push('direct')
  }
  if (scope.modality && scope.modality !== 'all') {
    tags.push(scope.modality)
  }
  if (scope.family && scope.family !== 'all') {
    tags.push(scope.family)
  }
  if (scope.display_tier && scope.display_tier !== 'unknown') {
    tags.push(scope.display_tier)
  }
  if (
    typeof scope.max_rate === 'number' &&
    Number.isFinite(scope.max_rate) &&
    scope.max_rate > 0
  ) {
    tags.push(`≤${formatRetailRate(scope.max_rate)}x`)
  }
  if (scope.quality_gate) {
    tags.push('quality-gate')
  }
  return tags
}
