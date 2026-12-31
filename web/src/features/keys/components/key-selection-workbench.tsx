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
import {
  AlertTriangle,
  ChevronDown,
  Clock,
  KeyRound,
  Settings2,
  ShieldAlert,
  SlidersHorizontal,
  WalletCards,
  Zap,
} from 'lucide-react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { DateTimePicker } from '@/components/datetime-picker'
import { MultiSelect } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/utils'

import type { ApiKeyFormValues } from '../lib/api-key-form'
import {
  DEFAULT_RETAIL_MARKUP,
  DISPLAY_TIER_CONFIG,
  FAMILY_OPTIONS,
  FAMILY_TIERS,
  generateAutoKeyName,
  getAllowedTierFamily,
  getAvailableFamiliesForModality,
  getDirectModelOptions,
  getSampleModelOptions,
  MODALITY_OPTIONS,
  parseClipReasons,
  QUICK_ENTRY_CARDS,
  STRATEGY_DESC_KEYS,
  type QuickCardId,
  type QuickPresetOption,
} from '../lib/key-selection'
import type {
  KeySelectionCapabilities,
  KeySelectionFamily,
  KeySelectionModality,
  RatePreviewResponse,
} from '../types'
import { KeySelectionPreviewPanel } from './key-selection-preview-panel'

export interface WorkbenchSelectionState {
  activeCardId: QuickCardId | null
  activeOptionId: string | null
  modality: KeySelectionModality
  family: KeySelectionFamily
  displayTier: string
  maxRate: string
  qualityGate: boolean
  sampleModel: string
  priceMode: boolean
  lockedLlmHint: string
}

export interface KeySelectionWorkbenchProps {
  form: UseFormReturn<ApiKeyFormValues>
  capabilities: KeySelectionCapabilities
  selection: WorkbenchSelectionState
  isDirect: boolean
  isUpdate: boolean
  models: readonly string[]
  advancedOpen: boolean
  onAdvancedOpenChange: (open: boolean) => void
  onSelectCard: (cardId: QuickCardId) => void
  onApplyPreset: (option: QuickPresetOption) => void
  onEnterExpert: () => void
  onSelectStrategyGroup: (groupId: string, qualityGate?: boolean) => void
  onToggleQualityGate: (checked: boolean) => void
  onSelectModality: (modality: KeySelectionModality) => void
  onSelectFamily: (family: KeySelectionFamily) => void
  onSelectDisplayTier: (tier: string) => void
  onChangeMaxRate: (value: string) => void
  onClearMaxRate: () => void
  onSampleModelChange: (model: string) => void
  onTogglePriceMode: () => void
  onSetExpiry: (months: number, days: number, hours: number) => void
  preview: RatePreviewResponse | null | undefined
  isPreviewLoading: boolean
  isPreviewError: boolean
  quotaLabel: string
  quotaPlaceholder: string
  tokensOnly: boolean
  currencyLabel: string
  maxRateError: string | null
}

function QuickCardBrandIcon({ cardId }: { cardId: QuickCardId }) {
  if (cardId === 'codex') {
    return (
      <svg viewBox='0 0 24 24' aria-hidden='true'>
        <defs>
          <linearGradient
            id='zz-codex-grad'
            x1='12'
            x2='12'
            y1='3'
            y2='21'
            gradientUnits='userSpaceOnUse'
          >
            <stop stopColor='#B1A7FF' />
            <stop offset='.5' stopColor='#7A9DFF' />
            <stop offset='1' stopColor='#3941FF' />
          </linearGradient>
        </defs>
        <path
          d='M9.064 3.344a4.578 4.578 0 012.285-.312c1 .115 1.891.54 2.673 1.275.01.01.024.017.037.021a.09.09 0 00.043 0 4.55 4.55 0 013.046.275l.047.022.116.057a4.581 4.581 0 012.188 2.399c.209.51.313 1.041.315 1.595a4.24 4.24 0 01-.134 1.223.123.123 0 00.03.115c.594.607.988 1.33 1.183 2.17.289 1.425-.007 2.71-.887 3.854l-.136.166a4.548 4.548 0 01-2.201 1.388.123.123 0 00-.081.076c-.191.551-.383 1.023-.74 1.494-.9 1.187-2.222 1.846-3.711 1.838-1.187-.006-2.239-.44-3.157-1.302a.107.107 0 00-.105-.024c-.388.125-.78.143-1.204.138a4.441 4.441 0 01-1.945-.466 4.544 4.544 0 01-1.61-1.335c-.152-.202-.303-.392-.414-.617a5.81 5.81 0 01-.37-.961 4.582 4.582 0 01-.014-2.298.124.124 0 00.006-.056.085.085 0 00-.027-.048 4.467 4.467 0 01-1.034-1.651 3.896 3.896 0 01-.251-1.192 5.189 5.189 0 01.141-1.6c.337-1.112.982-1.985 1.933-2.618.212-.141.413-.251.601-.33.215-.089.43-.164.646-.227a.098.098 0 00.065-.066 4.51 4.51 0 01.829-1.615 4.535 4.535 0 011.837-1.388zm3.482 10.565a.637.637 0 000 1.272h3.636a.637.637 0 100-1.272h-3.636zM8.462 9.23a.637.637 0 00-1.106.631l1.272 2.224-1.266 2.136a.636.636 0 101.095.649l1.454-2.455a.636.636 0 00.005-.64L8.462 9.23z'
          fill='url(#zz-codex-grad)'
        />
      </svg>
    )
  }
  if (cardId === 'claude') {
    return (
      <svg viewBox='0 0 24 24' aria-hidden='true'>
        <path
          clipRule='evenodd'
          d='M20.998 10.949H24v3.102h-3v3.028h-1.487V20H18v-2.921h-1.487V20H15v-2.921H9V20H7.488v-2.921H6V20H4.487v-2.921H3V14.05H0V10.95h3V5h17.998v5.949zM6 10.949h1.488V8.102H6v2.847zm10.51 0H18V8.102h-1.49v2.847z'
          fill='#D97757'
          fillRule='evenodd'
        />
      </svg>
    )
  }
  return (
    <svg viewBox='0 0 24 24' aria-hidden='true'>
      <path
        d='M23.748 4.482c-.254-.124-.364.113-.512.234-.051.039-.094.09-.137.136-.372.397-.806.657-1.373.626-.829-.046-1.537.214-2.163.848-.133-.782-.575-1.248-1.247-1.548-.352-.156-.708-.311-.955-.65-.172-.241-.219-.51-.305-.774-.055-.16-.11-.323-.293-.35-.2-.031-.278.136-.356.276-.313.572-.434 1.202-.422 1.84.027 1.436.633 2.58 1.838 3.393.137.093.172.187.129.323-.082.28-.18.552-.266.833-.055.179-.137.217-.329.14a5.526 5.526 0 01-1.736-1.18c-.857-.828-1.631-1.742-2.597-2.458a11.365 11.365 0 00-.689-.471c-.985-.957.13-1.743.388-1.836.27-.098.093-.432-.779-.428-.872.004-1.67.295-2.687.684a3.055 3.055 0 01-.465.137 9.597 9.597 0 00-2.883-.102c-1.885.21-3.39 1.102-4.497 2.623C.082 8.606-.231 10.684.152 12.85c.403 2.284 1.569 4.175 3.36 5.653 1.858 1.533 3.997 2.284 6.438 2.14 1.482-.085 3.133-.284 4.994-1.86.47.234.962.327 1.78.397.63.059 1.236-.03 1.705-.128.735-.156.684-.837.419-.961-2.155-1.004-1.682-.595-2.113-.926 1.096-1.296 2.746-2.642 3.392-7.003.05-.347.007-.565 0-.845-.004-.17.035-.237.23-.256a4.173 4.173 0 001.545-.475c1.396-.763 1.96-2.015 2.093-3.517.02-.23-.004-.467-.247-.588zM11.581 18c-2.089-1.642-3.102-2.183-3.52-2.16-.392.024-.321.471-.235.763.09.288.207.486.371.739.114.167.192.416-.113.603-.673.416-1.842-.14-1.897-.167-1.361-.802-2.5-1.86-3.301-3.307-.774-1.393-1.224-2.887-1.298-4.482-.02-.386.093-.522.477-.592a4.696 4.696 0 011.529-.039c2.132.312 3.946 1.265 5.468 2.774.868.86 1.525 1.887 2.202 2.891.72 1.066 1.494 2.082 2.48 2.914.348.292.625.514.891.677-.802.09-2.14.11-3.054-.614zm1-6.44a.306.306 0 01.415-.287.302.302 0 01.2.288.306.306 0 01-.31.307.303.303 0 01-.304-.308zm3.11 1.596c-.2.081-.399.151-.59.16a1.245 1.245 0 01-.798-.254c-.274-.23-.47-.358-.552-.758a1.73 1.73 0 01.016-.588c.07-.327-.008-.537-.239-.727-.187-.156-.426-.199-.688-.199a.559.559 0 01-.254-.078c-.11-.054-.2-.19-.114-.358.028-.054.16-.186.192-.21.356-.202.767-.136 1.146.016.352.144.618.408 1.001.782.391.451.462.576.685.914.176.265.336.537.445.848.067.195-.019.354-.25.452z'
        fill='#4D6BFE'
      />
    </svg>
  )
}

function getTrayHeaderKey(cardId: QuickCardId): string {
  if (cardId === 'codex') return 'zz.presetTrayHeaderCodex'
  if (cardId === 'claude') return 'zz.presetTrayHeaderClaude'
  return 'zz.presetTrayHeaderDsh'
}

export function KeySelectionWorkbench(props: KeySelectionWorkbenchProps) {
  const { t } = useTranslation()
  const form = props.form
  const selection = props.selection
  const capabilities = props.capabilities
  const selectedGroup = form.watch('group') || 'route-cost'
  const unlimitedQuota = form.watch('unlimited_quota')
  const customModels = form.watch('model_limits')

  const tierCalibrationReady = capabilities.tier_calibration_ready
  const calibrationNotice =
    capabilities.tier_calibration_notice || t('Tier calibration pending')

  const availableFamilies = getAvailableFamiliesForModality(selection.modality)
  const allowedTierFamily = getAllowedTierFamily({
    modality: selection.modality,
    family: selection.family,
  })
  const allowedTiers = allowedTierFamily
    ? (FAMILY_TIERS[allowedTierFamily] ?? [])
    : []

  const tierSelectDisabled =
    props.isDirect || !tierCalibrationReady || !allowedTierFamily

  const sampleModelOptions = (() => {
    if (props.isDirect) {
      const directOptions = getDirectModelOptions(
        selectedGroup,
        capabilities,
        props.preview
      )
      if (directOptions.length > 0) {
        if (
          selection.sampleModel &&
          !directOptions.includes(selection.sampleModel)
        ) {
          return [selection.sampleModel, ...directOptions]
        }
        return directOptions
      }
    }
    return getSampleModelOptions({
      modality: selection.modality,
      family: selection.family,
      sampleModelsMap: capabilities.sample_models,
      userModels: props.models,
    })
  })()

  const visibleGroups = capabilities.groups.filter(
    (g) => g.id !== 'route-priciest'
  )
  const canSwitchRouteCost = visibleGroups.some(
    (g) => g.id === 'route-cost' && g.status === 'open'
  )

  const expandedCard =
    QUICK_ENTRY_CARDS.find((card) => card.id === selection.activeCardId) ?? null
  const isExpertActive = !selection.activeCardId && !selection.activeOptionId

  const autoNameSample = generateAutoKeyName({
    group: selectedGroup,
    mode: props.isDirect ? 'direct' : 'routed',
    modality: selection.modality,
    family: selection.family,
    displayTier: selection.displayTier,
    qualityGate: selection.qualityGate,
    activeOptionId: selection.activeOptionId,
    suffix: 'a1b2',
  })

  const previewStatus = props.preview?.status
  const clip = parseClipReasons(props.preview?.clip_reasons)

  let tierPlaceholder = t('Unlimited tier')
  if (props.isDirect) {
    tierPlaceholder = t('Not applicable in direct mode')
  } else if (!tierCalibrationReady) {
    tierPlaceholder = calibrationNotice
  } else if (!allowedTierFamily) {
    tierPlaceholder =
      selection.modality !== 'all' && selection.modality !== 'llm'
        ? t('Display tiers are only available for LLM modality')
        : t('Select GPT, Claude, or Grok to filter by tier')
  }

  const formatTierDisplayLabel = (tierId: string) => {
    const meta = DISPLAY_TIER_CONFIG[tierId]
    if (!meta) return tierId
    return `${meta.badge ? `${meta.badge} ` : ''}${t(meta.labelKey)} (${meta.id})`
  }

  const selectedTierDisplayLabel =
    !tierSelectDisabled && selection.displayTier
      ? formatTierDisplayLabel(selection.displayTier)
      : tierPlaceholder

  const tierSelectItems: Record<string, string> = {
    __none__: tierPlaceholder,
  }
  for (const tierId of allowedTiers) {
    tierSelectItems[tierId] = formatTierDisplayLabel(tierId)
  }
  if (selection.displayTier && !(selection.displayTier in tierSelectItems)) {
    tierSelectItems[selection.displayTier] = formatTierDisplayLabel(
      selection.displayTier
    )
  }

  return (
    <div data-testid='key-selection-workbench' className='zz-workbench-grid'>
      {/* Row 1 (Fixed): Quick Presets + Connected Folder-Tab Tray */}
      <section
        aria-label={t('Quick Entry Presets')}
        className='zz-shortcuts-row'
      >
        <div className='zz-bookmark-rail'>
          <div className='zz-bookmark-tab is-primary'>
            <Zap className='size-3.5' aria-hidden='true' />
            <span>{t('zz.section.shortcuts')}</span>
          </div>
        </div>
        <div className='zz-section-body'>
          <div className='zz-shortcuts-bar'>
            <div className='zz-preset-cards-group'>
              {QUICK_ENTRY_CARDS.map((card) => {
                const isExpanded = selection.activeCardId === card.id
                const isActive = selection.activeCardId
                  ? isExpanded
                  : card.options.some(
                      (opt) => opt.id === selection.activeOptionId
                    )
                return (
                  <button
                    key={card.id}
                    type='button'
                    data-testid={`quick-card-${card.id}`}
                    data-active={isActive ? 'true' : 'false'}
                    data-expanded={isExpanded ? 'true' : 'false'}
                    aria-pressed={isActive}
                    aria-expanded={isExpanded}
                    onClick={() => props.onSelectCard(card.id)}
                    className='zz-quick-card'
                  >
                    <span className='zz-quick-icon-wrap'>
                      <QuickCardBrandIcon cardId={card.id} />
                    </span>
                    <span className='zz-quick-card-head'>
                      <span className='zz-quick-card-title'>{card.title}</span>
                      <span className='zz-quick-card-sub'>
                        {t(card.subtitleKey)}
                      </span>
                    </span>
                    {card.isDirect ? (
                      <span className='zz-quick-direct-pill'>
                        {t('Direct')}
                      </span>
                    ) : (
                      <span className='zz-quick-card-right'>
                        <span className='zz-options-count-tag'>
                          {t('zz.optionsCount3')}
                        </span>
                        <ChevronDown
                          className={cn(
                            'text-muted-foreground size-3.5 shrink-0 transition-transform',
                            isExpanded && 'text-primary rotate-180'
                          )}
                          aria-hidden='true'
                        />
                      </span>
                    )}
                  </button>
                )
              })}
            </div>

            <div className='zz-shortcuts-or-divider' aria-hidden='true'>
              <span>{t('zz.or')}</span>
            </div>

            <button
              type='button'
              data-testid='quick-card-expert'
              data-active={isExpertActive ? 'true' : 'false'}
              aria-pressed={isExpertActive}
              onClick={props.onEnterExpert}
              className='zz-expert-entry'
            >
              <span className='zz-expert-icon-circle'>
                <SlidersHorizontal className='size-4' aria-hidden='true' />
              </span>
              <span className='flex min-w-0 flex-1 flex-col gap-0.5'>
                <span className='flex items-center justify-between gap-1.5'>
                  <span className='text-[13px] leading-tight font-bold'>
                    {t("I'm an Expert")}
                  </span>
                  <span className='zz-expert-mode-pill'>
                    {isExpertActive && (
                      <span className='zz-expert-live-dot' aria-hidden='true' />
                    )}
                    {isExpertActive
                      ? t('zz.expertStatusActive')
                      : t('zz.expertStatusIdle')}
                  </span>
                </span>
                <span className='text-muted-foreground truncate text-[11px]'>
                  {t('zz.expertSubtitle')}
                </span>
              </span>
            </button>
          </div>

          {expandedCard && (
            <div
              data-testid={`preset-options-${expandedCard.id}`}
              data-owner={expandedCard.id}
              className='zz-quick-options-panel'
            >
              <div className='zz-preset-tray-header'>
                <span>{t(getTrayHeaderKey(expandedCard.id))}</span>
              </div>
              <div
                className='zz-quick-options-grid'
                data-single={
                  expandedCard.options.length === 1 ? 'true' : 'false'
                }
              >
                {expandedCard.options.map((option) => {
                  const isOptionActive = selection.activeOptionId === option.id
                  const tierGated =
                    option.requiresTierCalibration && !tierCalibrationReady
                  return (
                    <button
                      key={option.id}
                      type='button'
                      data-testid={`preset-option-${option.id}`}
                      data-active={isOptionActive ? 'true' : 'false'}
                      disabled={tierGated}
                      onClick={() => props.onApplyPreset(option)}
                      className='zz-quick-option-btn'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <span className='text-[13.5px] leading-snug font-semibold'>
                          {t(option.labelKey)}
                        </span>
                        {tierGated && (
                          <Badge variant='warning' className='text-[10px]'>
                            {calibrationNotice}
                          </Badge>
                        )}
                        {!tierGated && isOptionActive && (
                          <span className='zz-preset-selected-pill'>
                            {t('zz.presetSelected')}
                          </span>
                        )}
                      </div>
                      <span className='text-muted-foreground text-[11px] leading-snug'>
                        {t(option.subtitleKey)}
                      </span>
                    </button>
                  )
                })}
              </div>
            </div>
          )}
        </div>
      </section>

      {/* Row 2 Col 1: Left Form Column (Independent Scroll) */}
      <div className='zz-form-col'>
        {/* Edit-mode drift warning banners */}
        {props.isUpdate && previewStatus === 'unavailable' && (
          <div
            data-testid='edit-drift-banner'
            role='alert'
            className='border-destructive/40 bg-destructive/10 mx-4 mt-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-2.5 text-xs'
          >
            <div className='text-destructive flex items-center gap-2 font-medium'>
              <ShieldAlert className='size-4 shrink-0' aria-hidden='true' />
              <span>
                {t(
                  'This API key currently has no available route candidates (unavailable). You can still save changes or relax constraints.'
                )}
              </span>
            </div>
            <div className='flex flex-wrap gap-1.5'>
              {!props.isDirect &&
                (clip.clippedByMaxRate || selection.maxRate.trim() !== '') && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    className='h-7 px-2 text-xs'
                    onClick={props.onClearMaxRate}
                  >
                    {t('Clear Max Rate')}
                  </Button>
                )}
              {!props.isDirect &&
                (clip.clippedByTier || selection.displayTier !== '') && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    className='h-7 px-2 text-xs'
                    onClick={() => props.onSelectDisplayTier('')}
                  >
                    {t('Clear Tier Filter')}
                  </Button>
                )}
            </div>
          </div>
        )}

        {props.isUpdate && previewStatus === 'degraded' && (
          <div
            data-testid='edit-drift-banner'
            role='status'
            className='border-warning/40 bg-warning/10 mx-4 mt-3 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-2.5 text-xs'
          >
            <div className='text-warning flex items-center gap-2 font-medium'>
              <AlertTriangle className='size-4 shrink-0' aria-hidden='true' />
              <span>
                {t(
                  'This API key is currently in tight margin (degraded) state. Consider relaxing the max rate.'
                )}
              </span>
            </div>
            {!props.isDirect && selection.maxRate.trim() !== '' && (
              <Button
                type='button'
                variant='outline'
                size='sm'
                className='h-7 px-2 text-xs'
                onClick={props.onClearMaxRate}
              >
                {t('Clear Max Rate')}
              </Button>
            )}
          </div>
        )}

        {/* Section 1: Basic Information & Strategy */}
        <section className='zz-drawer-section'>
          <div className='zz-bookmark-rail'>
            <div className='zz-bookmark-tab is-info'>
              <KeyRound className='size-3.5' aria-hidden='true' />
              <span>{t('zz.section.basic')}</span>
            </div>
          </div>
          <div className='zz-section-body'>
            <FormField
              control={form.control}
              name='name'
              render={({ field }) => (
                <FormItem className='zz-form-row align-center space-y-0'>
                  <FormLabel className='zz-form-row-label'>
                    {t('Name')}
                  </FormLabel>
                  <div className='zz-form-row-control'>
                    <FormControl>
                      <Input
                        {...field}
                        placeholder={t(
                          'Leave blank to auto-generate: {{example}}',
                          { example: autoNameSample }
                        )}
                      />
                    </FormControl>
                    <FormMessage />
                  </div>
                </FormItem>
              )}
            />

            <div className='zz-form-row'>
              <div className='zz-form-row-label'>{t('Routing Strategy')}</div>
              <div className='zz-form-row-control'>
                <div
                  data-testid='strategy-groups-grid'
                  className='zz-strategy-grid'
                >
                  {visibleGroups.flatMap((group) => {
                    const isCost = group.id === 'route-cost'
                    const isComingSoon = group.status === 'coming_soon'
                    const isActive = isCost
                      ? selectedGroup === 'route-cost' && !selection.qualityGate
                      : selectedGroup === group.id
                    const descKey = STRATEGY_DESC_KEYS[group.id]
                    let strategyDesc = group.id
                    if (descKey) {
                      strategyDesc = t(descKey)
                    } else if (group.mode === 'direct') {
                      strategyDesc = t(
                        'Direct channel · bypasses policy routing'
                      )
                    }
                    const card = (
                      <button
                        key={group.id}
                        type='button'
                        data-testid={`strategy-group-${group.id}`}
                        data-active={isActive ? 'true' : 'false'}
                        aria-pressed={isActive}
                        disabled={isComingSoon}
                        onClick={() =>
                          props.onSelectStrategyGroup(group.id, false)
                        }
                        className='zz-strategy-card'
                      >
                        <span className='zz-strategy-card-top'>
                          <span className='zz-strategy-card-title'>
                            {isCost ? t('zz.strategyTitleCost') : group.label}
                          </span>
                          {isComingSoon && (
                            <Badge
                              variant='outline'
                              className='h-5 shrink-0 px-1.5 text-[10px] whitespace-nowrap'
                            >
                              {t('Coming soon')}
                            </Badge>
                          )}
                          {!isComingSoon && group.mode === 'direct' && (
                            <Badge
                              variant='secondary'
                              className='border-primary/40 bg-primary/10 text-primary h-5 shrink-0 px-1.5 text-[10px] whitespace-nowrap'
                            >
                              {t('Direct')}
                            </Badge>
                          )}
                        </span>
                        <span className='zz-strategy-card-desc'>
                          {strategyDesc}
                        </span>
                      </button>
                    )
                    if (!isCost) return [card]
                    const isQualityActive =
                      selectedGroup === 'route-cost' && selection.qualityGate
                    const qualityCard = (
                      <button
                        key='quality'
                        type='button'
                        data-testid='strategy-group-quality'
                        data-active={isQualityActive ? 'true' : 'false'}
                        aria-pressed={isQualityActive}
                        disabled={isComingSoon}
                        onClick={() =>
                          props.onSelectStrategyGroup('route-cost', true)
                        }
                        className='zz-strategy-card'
                      >
                        <span className='zz-strategy-card-top'>
                          <span className='zz-strategy-card-title'>
                            {t('zz.strategyTitleQuality')}
                          </span>
                        </span>
                        <span className='zz-strategy-card-desc'>
                          {t('zz.strategyDescQuality')}
                        </span>
                      </button>
                    )
                    return [card, qualityCard]
                  })}
                </div>

                {props.isDirect && (
                  <div
                    data-testid='direct-channel-notice'
                    className='zz-direct-notice'
                  >
                    <span>{t('zz.directChannelNotice')}</span>
                  </div>
                )}
              </div>
            </div>
          </div>
        </section>

        {/* Section 2: Scope & Rate Limit */}
        <section className='zz-drawer-section'>
          <div className='zz-bookmark-rail'>
            <div className='zz-bookmark-tab is-primary'>
              <SlidersHorizontal className='size-3.5' aria-hidden='true' />
              <span>{t('zz.section.scope')}</span>
            </div>
          </div>
          <div className='zz-section-body'>
            <div className='zz-form-row align-center'>
              <div className='zz-form-row-label'>{t('Modality')}</div>
              <div className='zz-form-row-control'>
                <div
                  role='tablist'
                  aria-label={t('Modality')}
                  className='flex flex-wrap gap-1.5'
                >
                  {MODALITY_OPTIONS.map((mod) => {
                    const isActive = selection.modality === mod.id
                    return (
                      <button
                        key={mod.id}
                        type='button'
                        role='tab'
                        aria-selected={isActive}
                        disabled={props.isDirect}
                        onClick={() => props.onSelectModality(mod.id)}
                        className='zz-modality-tab'
                      >
                        {t(mod.labelKey)}
                      </button>
                    )
                  })}
                </div>
              </div>
            </div>

            <div className='zz-form-row'>
              <div className='zz-form-row-label'>{t('Model Family')}</div>
              <div className='zz-form-row-control'>
                <div className='flex flex-wrap gap-1.5'>
                  {FAMILY_OPTIONS.map((fam) => {
                    const isActive = selection.family === fam.id
                    const isEnabled =
                      !props.isDirect && availableFamilies.includes(fam.id)
                    return (
                      <button
                        key={fam.id}
                        type='button'
                        aria-pressed={isActive}
                        disabled={!isEnabled}
                        onClick={() => props.onSelectFamily(fam.id)}
                        className='zz-family-pill'
                      >
                        {t(fam.labelKey)}
                      </button>
                    )
                  })}
                </div>

                {customModels.length > 0 && !props.isDirect && (
                  <div
                    data-testid='custom-model-override-banner'
                    className='zz-override-banner'
                  >
                    <span>
                      {t('zz.customModelOverride', {
                        count: customModels.length,
                      })}
                    </span>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      className='h-6 px-2 text-xs'
                      onClick={() =>
                        form.setValue('model_limits', [], { shouldDirty: true })
                      }
                    >
                      {t('zz.restoreAutoScope')}
                    </Button>
                  </div>
                )}
              </div>
            </div>

            <div className='zz-form-row align-center'>
              <label
                htmlFor='display-tier-select'
                className='zz-form-row-label'
              >
                {t('Display Tier')}
              </label>
              <div className='zz-form-row-control'>
                <div className='flex flex-wrap items-center gap-2'>
                  <div className='min-w-[220px] flex-1'>
                    <Select
                      value={selection.displayTier || '__none__'}
                      items={tierSelectItems}
                      disabled={tierSelectDisabled}
                      onValueChange={(value) => {
                        props.onSelectDisplayTier(
                          value === '__none__' || value == null ? '' : value
                        )
                      }}
                    >
                      <SelectTrigger
                        id='display-tier-select'
                        aria-label={t('Display Tier')}
                        className='w-full'
                      >
                        <SelectValue placeholder={tierPlaceholder}>
                          {selectedTierDisplayLabel}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value='__none__'>
                          {tierPlaceholder}
                        </SelectItem>
                        {allowedTiers.map((tierId) => {
                          const meta = DISPLAY_TIER_CONFIG[tierId]
                          const label = formatTierDisplayLabel(tierId)
                          return (
                            <SelectItem
                              key={tierId}
                              value={tierId}
                              className='py-1.5'
                            >
                              <div className='flex flex-col gap-0.5 whitespace-normal'>
                                <span className='text-sm leading-tight font-medium'>
                                  {label}
                                </span>
                                {meta && (
                                  <span className='text-muted-foreground text-[11px] leading-snug'>
                                    {t(meta.descriptionKey)}
                                  </span>
                                )}
                              </div>
                            </SelectItem>
                          )
                        })}
                      </SelectContent>
                    </Select>
                  </div>
                  {!tierCalibrationReady && (
                    <Badge
                      data-testid='tier-calibration-notice'
                      variant='warning'
                      className='shrink-0 text-xs'
                    >
                      {calibrationNotice}
                    </Badge>
                  )}
                </div>
                {selection.lockedLlmHint && !props.isDirect && (
                  <p
                    data-testid='locked-llm-hint'
                    className='text-primary text-xs font-medium'
                  >
                    {selection.lockedLlmHint}
                  </p>
                )}
              </div>
            </div>

            <div className='zz-form-row align-center'>
              <label htmlFor='field-max-rate' className='zz-form-row-label'>
                {t('Max Retail Rate')}
              </label>
              <div className='zz-form-row-control'>
                <div className='flex flex-wrap items-center gap-2'>
                  <div className='relative w-full max-w-[230px]'>
                    <Input
                      id='field-max-rate'
                      type='number'
                      step='any'
                      min='0'
                      disabled={props.isDirect}
                      value={selection.maxRate}
                      onChange={(e) => props.onChangeMaxRate(e.target.value)}
                      placeholder={
                        props.isDirect
                          ? t('Not applicable in direct mode')
                          : t('Leave blank for unlimited')
                      }
                      className='pr-7 font-mono'
                    />
                    <span className='text-muted-foreground pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 text-xs'>
                      x
                    </span>
                  </div>
                  <span className='text-muted-foreground text-xs whitespace-nowrap'>
                    {props.isDirect
                      ? t('zz.directNotApplicableShort')
                      : t('zz.retailBasisHint', {
                          markup:
                            capabilities.default_markup ||
                            DEFAULT_RETAIL_MARKUP,
                        })}
                  </span>
                  {selection.maxRate.trim() !== '' && (
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      className='h-7 px-2 text-xs'
                      disabled={props.isDirect}
                      onClick={props.onClearMaxRate}
                    >
                      {t('Clear')}
                    </Button>
                  )}
                </div>
                {props.maxRateError && (
                  <p className='text-destructive text-xs'>
                    {props.maxRateError}
                  </p>
                )}
              </div>
            </div>
          </div>
        </section>

        {/* Section 3: Quota Settings */}
        <section className='zz-drawer-section'>
          <div className='zz-bookmark-rail'>
            <div className='zz-bookmark-tab is-success'>
              <WalletCards className='size-3.5' aria-hidden='true' />
              <span>{t('zz.section.quota')}</span>
            </div>
          </div>
          <div className='zz-section-body'>
            <FormField
              control={form.control}
              name='unlimited_quota'
              render={({ field }) => (
                <FormItem className='zz-form-row align-center space-y-0'>
                  <FormLabel className='zz-form-row-label'>
                    {t('Unlimited Quota')}
                  </FormLabel>
                  <div className='flex items-center gap-2.5'>
                    <FormControl>
                      <Switch
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    </FormControl>
                    <span className='text-muted-foreground text-xs'>
                      {t('zz.unlimitedNoCap')}
                    </span>
                  </div>
                </FormItem>
              )}
            />

            {!unlimitedQuota && (
              <FormField
                control={form.control}
                name='remain_quota_dollars'
                render={({ field }) => (
                  <FormItem className='zz-form-row align-center space-y-0'>
                    <FormLabel className='zz-form-row-label'>
                      {props.quotaLabel}
                    </FormLabel>
                    <div className='zz-form-row-control'>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          step={props.tokensOnly ? 1 : 0.01}
                          placeholder={props.quotaPlaceholder}
                          className='max-w-[230px]'
                          onChange={(e) =>
                            field.onChange(
                              Number.parseFloat(e.target.value) || 0
                            )
                          }
                        />
                      </FormControl>
                      <FormDescription className='text-xs'>
                        {props.tokensOnly
                          ? t('Enter the quota amount in tokens')
                          : t('Enter the quota amount in {{currency}}', {
                              currency: props.currencyLabel,
                            })}
                      </FormDescription>
                      <FormMessage />
                    </div>
                  </FormItem>
                )}
              />
            )}
          </div>
        </section>

        {/* Section 4: Validity & Quantity */}
        <section className='zz-drawer-section'>
          <div className='zz-bookmark-rail'>
            <div className='zz-bookmark-tab is-neutral'>
              <Clock className='size-3.5' aria-hidden='true' />
              <span>{t('zz.section.expiry')}</span>
            </div>
          </div>
          <div className='zz-section-body'>
            <FormField
              control={form.control}
              name='expired_time'
              render={({ field }) => (
                <FormItem className='zz-form-row align-center space-y-0'>
                  <FormLabel className='zz-form-row-label'>
                    {t('Expiration Time')}
                  </FormLabel>
                  <div className='zz-form-row-control'>
                    <div className='grid gap-2 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center'>
                      <FormControl>
                        <DateTimePicker
                          value={field.value ?? undefined}
                          onChange={(date) => field.onChange(date ?? null)}
                          placeholder={t('Never expires')}
                          className='min-w-0 [&_input[type=time]]:w-24 sm:[&_input[type=time]]:w-32'
                        />
                      </FormControl>
                      <div className='flex flex-wrap items-center gap-1.5 sm:flex-nowrap'>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-7 px-2 text-xs'
                          onClick={() => props.onSetExpiry(0, 0, 0)}
                        >
                          {t('zz.expiryNever')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-7 px-2 text-xs'
                          onClick={() => props.onSetExpiry(1, 0, 0)}
                        >
                          {t('1 Month')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-7 px-2 text-xs'
                          onClick={() => props.onSetExpiry(0, 1, 0)}
                        >
                          {t('1 Day')}
                        </Button>
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          className='h-7 px-2 text-xs'
                          onClick={() => props.onSetExpiry(0, 0, 1)}
                        >
                          {t('1 Hour')}
                        </Button>
                      </div>
                    </div>
                    <FormMessage />
                  </div>
                </FormItem>
              )}
            />

            {!props.isUpdate && (
              <FormField
                control={form.control}
                name='tokenCount'
                render={({ field }) => (
                  <FormItem className='zz-form-row align-center space-y-0'>
                    <FormLabel className='zz-form-row-label'>
                      {t('Quantity')}
                    </FormLabel>
                    <div className='zz-form-row-control'>
                      <FormControl>
                        <Input
                          {...field}
                          type='number'
                          min='1'
                          className='max-w-[160px]'
                          placeholder={t('Number of keys to create')}
                          onChange={(e) =>
                            field.onChange(
                              Number.parseInt(e.target.value, 10) || 1
                            )
                          }
                        />
                      </FormControl>
                      <FormMessage />
                    </div>
                  </FormItem>
                )}
              />
            )}
          </div>
        </section>

        {/* Section 5: Advanced Settings (Collapsible) */}
        <Collapsible
          open={props.advancedOpen}
          onOpenChange={props.onAdvancedOpenChange}
        >
          <section className='zz-drawer-section'>
            <div className='zz-bookmark-rail'>
              <button
                type='button'
                aria-expanded={props.advancedOpen}
                onClick={() => props.onAdvancedOpenChange(!props.advancedOpen)}
                className='zz-bookmark-tab is-neutral zz-bookmark-toggle-btn'
              >
                <Settings2 className='size-3.5' aria-hidden='true' />
                <span>{t('zz.section.advanced')}</span>
              </button>
            </div>
            <div className='zz-section-body'>
              <CollapsibleTrigger
                render={
                  <button
                    type='button'
                    className='hover:bg-muted/60 flex w-full items-center justify-between gap-2 rounded-md px-1 py-1 text-left transition-colors'
                  />
                }
              >
                <span className='text-muted-foreground text-xs'>
                  {t('Set API key access restrictions')}
                </span>
                <ChevronDown
                  className={cn(
                    'text-muted-foreground size-4 shrink-0 transition-transform',
                    props.advancedOpen && 'rotate-180'
                  )}
                  aria-hidden='true'
                />
              </CollapsibleTrigger>

              <CollapsibleContent>
                <div className='flex flex-col gap-3 pt-2'>
                  <FormField
                    control={form.control}
                    name='model_limits'
                    render={({ field }) => (
                      <FormItem className='zz-form-row space-y-0'>
                        <FormLabel className='zz-form-row-label'>
                          {t('Model Limits')}
                        </FormLabel>
                        <div className='zz-form-row-control'>
                          <div className='flex items-start gap-2'>
                            <div className='min-w-0 flex-1'>
                              <FormControl>
                                <MultiSelect
                                  disabled={props.isDirect}
                                  options={props.models.map((m) => ({
                                    label: m,
                                    value: m,
                                  }))}
                                  selected={field.value}
                                  onChange={field.onChange}
                                  maxVisibleChips={4}
                                  placeholder={
                                    props.isDirect
                                      ? t('Not applicable in direct mode')
                                      : t('Select models (empty for allow all)')
                                  }
                                />
                              </FormControl>
                            </div>
                            {field.value.length > 0 && !props.isDirect && (
                              <Button
                                type='button'
                                variant='ghost'
                                size='sm'
                                className='h-8 shrink-0 px-2 text-xs'
                                onClick={() => field.onChange([])}
                              >
                                {t('zz.restoreAutoScope')}
                              </Button>
                            )}
                          </div>
                          <FormMessage />
                        </div>
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='allow_ips'
                    render={({ field }) => (
                      <FormItem className='zz-form-row space-y-0'>
                        <FormLabel className='zz-form-row-label'>
                          {t('IP Whitelist (supports CIDR)')}
                        </FormLabel>
                        <div className='zz-form-row-control'>
                          <FormControl>
                            <Textarea
                              {...field}
                              className='min-h-20 resize-none'
                              placeholder={t(
                                'One IP per line (empty for no restriction)'
                              )}
                              rows={3}
                            />
                          </FormControl>
                          <FormDescription className='text-xs'>
                            {t(
                              'Do not over-trust this feature. IP may be spoofed. Please use with nginx, CDN and other gateways.'
                            )}
                          </FormDescription>
                          <FormMessage />
                        </div>
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='allow_user_quota_query'
                    render={({ field }) => (
                      <FormItem className='zz-form-row align-center space-y-0'>
                        <FormLabel className='zz-form-row-label'>
                          {t('Allow querying user quota')}
                        </FormLabel>
                        <div className='flex items-center justify-between gap-3'>
                          <FormDescription className='text-xs'>
                            {t(
                              "When enabled, this API key can be used to check your account's remaining and used quota."
                            )}
                          </FormDescription>
                          <FormControl>
                            <Switch
                              checked={field.value}
                              onCheckedChange={field.onChange}
                            />
                          </FormControl>
                        </div>
                      </FormItem>
                    )}
                  />
                </div>
              </CollapsibleContent>
            </div>
          </section>
        </Collapsible>
      </div>

      {/* Row 2 Col 2: Right Live Preview Panel (Independent Scroll) */}
      <KeySelectionPreviewPanel
        group={selectedGroup}
        isDirect={props.isDirect}
        modality={selection.modality}
        family={selection.family}
        displayTier={selection.displayTier}
        maxRate={selection.maxRate}
        qualityGate={selection.qualityGate}
        customModelsCount={customModels.length}
        tierCalibrationReady={tierCalibrationReady}
        tierCalibrationNotice={calibrationNotice}
        priceMode={selection.priceMode}
        onTogglePriceMode={props.onTogglePriceMode}
        sampleModel={selection.sampleModel}
        sampleModelOptions={sampleModelOptions}
        onSampleModelChange={props.onSampleModelChange}
        preview={props.preview}
        isPreviewLoading={props.isPreviewLoading}
        isPreviewError={props.isPreviewError}
        defaultMarkup={capabilities.default_markup || DEFAULT_RETAIL_MARKUP}
        isUpdate={props.isUpdate}
        onRelaxMaxRate={props.onClearMaxRate}
        onRelaxTier={() => props.onSelectDisplayTier('')}
        onRelaxQualityGate={() => props.onToggleQualityGate(false)}
        onSwitchRouteCost={() => props.onSelectStrategyGroup('route-cost')}
        canSwitchRouteCost={canSwitchRouteCost}
      />
    </div>
  )
}
