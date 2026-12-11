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
  Cpu,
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
import {
  SideDrawerSection,
  SideDrawerSectionHeader,
  sideDrawerSwitchItemClassName,
} from '@/components/drawer-layout'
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
  DISPLAY_TIER_CONFIG,
  FAMILY_OPTIONS,
  FAMILY_TIERS,
  generateAutoKeyName,
  getAllowedTierFamily,
  getAvailableFamiliesForModality,
  getSampleModelOptions,
  MODALITY_OPTIONS,
  parseClipReasons,
  QUICK_ENTRY_CARDS,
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
  onSelectStrategyGroup: (groupId: string) => void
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

  const sampleModelOptions = getSampleModelOptions({
    modality: selection.modality,
    family: selection.family,
    sampleModelsMap: capabilities.sample_models,
    userModels: props.models,
  })

  const visibleGroups = capabilities.groups.filter(
    (g) => g.id !== 'route-priciest'
  )
  const canSwitchRouteCost = visibleGroups.some(
    (g) => g.id === 'route-cost' && g.status === 'open'
  )

  const expandedCard =
    QUICK_ENTRY_CARDS.find(
      (card) => card.id === selection.activeCardId && !card.isDirect
    ) ?? null
  const isExpertActive = !selection.activeCardId && !selection.activeOptionId

  const autoNameSample = generateAutoKeyName({
    group: selectedGroup,
    modality: selection.modality,
    family: selection.family,
    displayTier: selection.displayTier,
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

  return (
    <div
      data-testid='key-selection-workbench'
      className='zz-workbench zz-workbench-surface flex flex-col gap-5'
    >
      {/* Top 4 Fixed Entry Cards */}
      <section
        aria-label={t('Quick Entry Presets')}
        className='zz-workbench-card space-y-3 rounded-xl border p-4 shadow-xs'
      >
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-2 text-sm font-semibold'>
            <Zap className='text-primary size-4' aria-hidden='true' />
            <span>{t('Quick Presets')}</span>
          </div>
          <span className='text-muted-foreground text-xs'>
            {t('Selecting a preset populates the form without creating a key')}
          </span>
        </div>

        <div className='grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4'>
          {QUICK_ENTRY_CARDS.map((card) => {
            const isActive =
              selection.activeCardId === card.id ||
              card.options.some((opt) => opt.id === selection.activeOptionId)
            return (
              <button
                key={card.id}
                type='button'
                data-testid={`quick-card-${card.id}`}
                data-active={isActive ? 'true' : 'false'}
                aria-pressed={isActive}
                onClick={() => props.onSelectCard(card.id)}
                className='zz-workbench-choice flex items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 text-left'
              >
                <div className='min-w-0'>
                  <div className='flex items-center gap-2 text-sm font-semibold'>
                    <span>{card.title}</span>
                    {card.isDirect && (
                      <Badge
                        variant='secondary'
                        className='h-4 px-1.5 text-[10px]'
                      >
                        {t('Direct')}
                      </Badge>
                    )}
                  </div>
                  <p className='text-muted-foreground mt-0.5 truncate text-xs'>
                    {t(card.subtitleKey)}
                  </p>
                </div>
                {!card.isDirect && (
                  <ChevronDown
                    className={cn(
                      'text-muted-foreground size-4 shrink-0 transition-transform',
                      selection.activeCardId === card.id && 'rotate-180'
                    )}
                    aria-hidden='true'
                  />
                )}
              </button>
            )
          })}

          <button
            type='button'
            data-testid='quick-card-expert'
            data-active={isExpertActive ? 'true' : 'false'}
            aria-pressed={isExpertActive}
            onClick={props.onEnterExpert}
            className='zz-workbench-choice flex items-center justify-between gap-3 rounded-xl border px-3.5 py-2.5 text-left'
          >
            <div className='min-w-0'>
              <div className='flex items-center gap-2 text-sm font-semibold'>
                <SlidersHorizontal
                  className='text-primary size-4 shrink-0'
                  aria-hidden='true'
                />
                <span>{t("I'm an Expert")}</span>
              </div>
              <p className='text-muted-foreground mt-0.5 truncate text-xs'>
                {t('Customize strategy, modality, tier & max rate')}
              </p>
            </div>
          </button>
        </div>

        {expandedCard && (
          <div
            data-testid={`preset-options-${expandedCard.id}`}
            className='grid grid-cols-1 gap-2 pt-1 sm:grid-cols-3'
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
                  className='zz-workbench-choice flex flex-col gap-1 rounded-lg border px-3 py-2.5 text-left disabled:cursor-not-allowed disabled:opacity-55'
                >
                  <div className='flex items-center justify-between gap-2'>
                    <span className='text-sm font-semibold'>
                      {t(option.labelKey)}
                    </span>
                    {tierGated && (
                      <Badge variant='warning' className='text-[10px]'>
                        {calibrationNotice}
                      </Badge>
                    )}
                  </div>
                  <span className='text-muted-foreground text-xs'>
                    {t(option.subtitleKey)}
                  </span>
                </button>
              )
            })}
          </div>
        )}
      </section>

      {/* Edit-mode drift warning banner */}
      {props.isUpdate && previewStatus === 'unavailable' && (
        <div
          data-testid='edit-drift-banner'
          role='alert'
          className='border-destructive/40 bg-destructive/10 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 text-xs'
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
          className='border-warning/40 bg-warning/10 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 text-xs'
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

      {/* Two-Column Workbench Body */}
      <div className='grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_360px] lg:items-start'>
        <div className='flex min-w-0 flex-col gap-6'>
          {/* 1. Basic Information & Strategy */}
          <SideDrawerSection>
            <SideDrawerSectionHeader
              title={t('Basic Information')}
              description={t(
                'Set key name, routing strategy, and anti-downgrade protection'
              )}
              icon={<KeyRound className='size-4' />}
              iconTone='info'
            />

            <FormField
              control={form.control}
              name='name'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Name')}</FormLabel>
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
                </FormItem>
              )}
            />

            <div className='space-y-2'>
              <div className='text-sm font-medium'>{t('Routing Strategy')}</div>
              <div
                data-testid='strategy-groups-grid'
                className='grid grid-cols-1 gap-2 sm:grid-cols-2'
              >
                {visibleGroups.map((group) => {
                  const isActive = selectedGroup === group.id
                  const isComingSoon = group.status === 'coming_soon'
                  return (
                    <button
                      key={group.id}
                      type='button'
                      data-testid={`strategy-group-${group.id}`}
                      data-active={isActive ? 'true' : 'false'}
                      aria-pressed={isActive}
                      disabled={isComingSoon}
                      onClick={() => props.onSelectStrategyGroup(group.id)}
                      className='zz-workbench-choice flex items-center justify-between gap-2 rounded-lg border px-3 py-2.5 text-left disabled:cursor-not-allowed disabled:opacity-55'
                    >
                      <div className='min-w-0'>
                        <div className='text-sm font-semibold'>
                          {group.label}
                        </div>
                        <div className='text-muted-foreground font-mono text-[11px]'>
                          {group.id}
                        </div>
                      </div>
                      {isComingSoon && (
                        <Badge variant='outline' className='shrink-0 text-xs'>
                          {t('Coming soon')}
                        </Badge>
                      )}
                      {!isComingSoon && group.mode === 'direct' && (
                        <Badge variant='secondary' className='shrink-0 text-xs'>
                          {t('Direct')}
                        </Badge>
                      )}
                    </button>
                  )
                })}
              </div>
            </div>

            <div className={sideDrawerSwitchItemClassName()}>
              <div className='flex flex-col gap-0.5'>
                <label
                  htmlFor='quality-gate-switch'
                  className='text-sm leading-none font-medium'
                >
                  {t('Anti-Downgrade Guard (quality_gate)')}
                </label>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'Orthogonal quality guard that filters out downgraded upstream pools'
                  )}
                </p>
              </div>
              <Switch
                id='quality-gate-switch'
                checked={!props.isDirect && selection.qualityGate}
                disabled={props.isDirect}
                onCheckedChange={props.onToggleQualityGate}
              />
            </div>
          </SideDrawerSection>

          {/* 2. Scope & Rate Limit */}
          <SideDrawerSection>
            <SideDrawerSectionHeader
              title={t('Scope & Rate Limit')}
              description={t(
                'Filter by modality, model family, display tier, and max retail rate'
              )}
              icon={<Cpu className='size-4' />}
              iconTone='primary'
            />

            <div className='space-y-2'>
              <div className='text-sm font-medium'>{t('Modality')}</div>
              <div
                role='tablist'
                aria-label={t('Modality')}
                className='flex flex-wrap gap-1.5'
              >
                {MODALITY_OPTIONS.map((mod) => {
                  const isActive = selection.modality === mod.id
                  return (
                    <Button
                      key={mod.id}
                      type='button'
                      role='tab'
                      aria-selected={isActive}
                      variant={isActive ? 'default' : 'outline'}
                      size='sm'
                      disabled={props.isDirect}
                      onClick={() => props.onSelectModality(mod.id)}
                      className='h-8 px-3 text-xs'
                    >
                      {t(mod.labelKey)}
                    </Button>
                  )
                })}
              </div>
            </div>

            <div className='space-y-2'>
              <div className='text-sm font-medium'>{t('Model Family')}</div>
              <div className='flex flex-wrap gap-1.5'>
                {FAMILY_OPTIONS.map((fam) => {
                  const isActive = selection.family === fam.id
                  const isEnabled =
                    !props.isDirect && availableFamilies.includes(fam.id)
                  return (
                    <Button
                      key={fam.id}
                      type='button'
                      aria-pressed={isActive}
                      variant={isActive ? 'default' : 'outline'}
                      size='sm'
                      disabled={!isEnabled}
                      onClick={() => props.onSelectFamily(fam.id)}
                      className='h-8 px-3 text-xs'
                    >
                      {t(fam.labelKey)}
                    </Button>
                  )
                })}
              </div>
            </div>

            <div className='space-y-2'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <label
                  htmlFor='display-tier-select'
                  className='text-sm font-medium'
                >
                  {t('Display Tier')}
                </label>
                {!tierCalibrationReady && (
                  <Badge
                    data-testid='tier-calibration-notice'
                    variant='warning'
                    className='text-xs'
                  >
                    {calibrationNotice}
                  </Badge>
                )}
              </div>
              <Select
                value={selection.displayTier || '__none__'}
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
                  <SelectValue placeholder={tierPlaceholder} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value='__none__'>{tierPlaceholder}</SelectItem>
                  {allowedTiers.map((tierId) => {
                    const meta = DISPLAY_TIER_CONFIG[tierId]
                    const label = meta
                      ? `${meta.badge ? `${meta.badge} ` : ''}${t(meta.labelKey)} (${tierId})`
                      : tierId
                    return (
                      <SelectItem key={tierId} value={tierId}>
                        {label}
                      </SelectItem>
                    )
                  })}
                </SelectContent>
              </Select>
              {selection.lockedLlmHint && !props.isDirect && (
                <p
                  data-testid='locked-llm-hint'
                  className='text-primary text-xs font-medium'
                >
                  {selection.lockedLlmHint}
                </p>
              )}
            </div>

            <div className='space-y-2'>
              <label htmlFor='field-max-rate' className='text-sm font-medium'>
                {t('Max Retail Rate')}
              </label>
              <div className='flex items-center gap-2'>
                <div className='relative flex-1'>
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
                    className='pr-8'
                  />
                  <span className='text-muted-foreground pointer-events-none absolute top-1/2 right-3 -translate-y-1/2 text-xs'>
                    x
                  </span>
                </div>
                {selection.maxRate.trim() !== '' && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={props.isDirect}
                    onClick={props.onClearMaxRate}
                  >
                    {t('Clear')}
                  </Button>
                )}
              </div>
              {props.maxRateError && (
                <p className='text-destructive text-xs'>{props.maxRateError}</p>
              )}
            </div>
          </SideDrawerSection>

          {/* 3. Quota Settings */}
          <SideDrawerSection>
            <SideDrawerSectionHeader
              title={t('Quota Settings')}
              description={t('Set quota amount and limits')}
              icon={<WalletCards className='size-4' />}
              iconTone='success'
            />
            {!unlimitedQuota && (
              <FormField
                control={form.control}
                name='remain_quota_dollars'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{props.quotaLabel}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        step={props.tokensOnly ? 1 : 0.01}
                        placeholder={props.quotaPlaceholder}
                        onChange={(e) =>
                          field.onChange(Number.parseFloat(e.target.value) || 0)
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {props.tokensOnly
                        ? t('Enter the quota amount in tokens')
                        : t('Enter the quota amount in {{currency}}', {
                            currency: props.currencyLabel,
                          })}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            <FormField
              control={form.control}
              name='unlimited_quota'
              render={({ field }) => (
                <FormItem className={sideDrawerSwitchItemClassName()}>
                  <div className='flex flex-col gap-0.5'>
                    <FormLabel className='text-sm'>
                      {t('Unlimited Quota')}
                    </FormLabel>
                    <FormDescription className='text-xs'>
                      {t('Enable unlimited quota for this API key')}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
          </SideDrawerSection>

          {/* 4. Validity & Quantity */}
          <SideDrawerSection>
            <SideDrawerSectionHeader
              title={t('Validity & Quantity')}
              description={t('Set expiration time and batch creation count')}
              icon={<Clock className='size-4' />}
              iconTone='neutral'
            />
            <FormField
              control={form.control}
              name='expired_time'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Expiration Time')}</FormLabel>
                  <div className='grid gap-2 sm:grid-cols-[minmax(0,1fr)_auto] sm:items-center'>
                    <FormControl>
                      <DateTimePicker
                        value={field.value ?? undefined}
                        onChange={(date) => field.onChange(date ?? null)}
                        placeholder={t('Never expires')}
                        className='min-w-0 [&_input[type=time]]:w-24 sm:[&_input[type=time]]:w-32'
                      />
                    </FormControl>
                    <div className='grid grid-cols-4 gap-2 sm:flex'>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        className='px-2 text-xs sm:px-3 sm:text-sm'
                        onClick={() => props.onSetExpiry(0, 0, 0)}
                      >
                        {t('Never')}
                      </Button>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        className='px-2 text-xs sm:px-3 sm:text-sm'
                        onClick={() => props.onSetExpiry(1, 0, 0)}
                      >
                        {t('1 Month')}
                      </Button>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        className='px-2 text-xs sm:px-3 sm:text-sm'
                        onClick={() => props.onSetExpiry(0, 1, 0)}
                      >
                        {t('1 Day')}
                      </Button>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        className='px-2 text-xs sm:px-3 sm:text-sm'
                        onClick={() => props.onSetExpiry(0, 0, 1)}
                      >
                        {t('1 Hour')}
                      </Button>
                    </div>
                  </div>
                  <FormMessage />
                </FormItem>
              )}
            />

            {!props.isUpdate && (
              <FormField
                control={form.control}
                name='tokenCount'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Quantity')}</FormLabel>
                    <FormControl>
                      <Input
                        {...field}
                        type='number'
                        min='1'
                        placeholder={t('Number of keys to create')}
                        onChange={(e) =>
                          field.onChange(
                            Number.parseInt(e.target.value, 10) || 1
                          )
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {t(
                        'Create multiple API keys at once (random suffix will be added to names)'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}
          </SideDrawerSection>

          {/* 5. Advanced Settings */}
          <Collapsible
            open={props.advancedOpen}
            onOpenChange={props.onAdvancedOpenChange}
          >
            <SideDrawerSection>
              <CollapsibleTrigger
                render={
                  <button
                    type='button'
                    className='hover:bg-muted/40 flex w-full items-center gap-3 rounded-md py-1.5 text-left transition-colors'
                  />
                }
              >
                <SideDrawerSectionHeader
                  className='flex-1'
                  title={t('Advanced Settings')}
                  description={t('Set API key access restrictions')}
                  icon={<Settings2 className='size-4' />}
                />
                <ChevronDown
                  className={cn(
                    'text-muted-foreground size-4 shrink-0 transition-transform',
                    props.advancedOpen && 'rotate-180'
                  )}
                />
              </CollapsibleTrigger>
              <CollapsibleContent>
                <div className='flex flex-col gap-4 pt-2'>
                  <FormField
                    control={form.control}
                    name='model_limits'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Model Limits')}</FormLabel>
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
                        <FormDescription>
                          {t('Limit which models can be used with this key')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='allow_ips'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('IP Whitelist (supports CIDR)')}
                        </FormLabel>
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
                        <FormDescription>
                          {t(
                            'Do not over-trust this feature. IP may be spoofed. Please use with nginx, CDN and other gateways.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />

                  <FormField
                    control={form.control}
                    name='allow_user_quota_query'
                    render={({ field }) => (
                      <FormItem className={sideDrawerSwitchItemClassName()}>
                        <div className='flex flex-col gap-0.5'>
                          <FormLabel className='text-sm'>
                            {t('Allow querying user quota')}
                          </FormLabel>
                          <FormDescription className='text-xs'>
                            {t(
                              "When enabled, this API key can be used to check your account's remaining and used quota."
                            )}
                          </FormDescription>
                        </div>
                        <FormControl>
                          <Switch
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                      </FormItem>
                    )}
                  />
                </div>
              </CollapsibleContent>
            </SideDrawerSection>
          </Collapsible>
        </div>

        {/* Right Column: Retail Rate Focus Panel + Scope Summary */}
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
          defaultMarkup={capabilities.default_markup || 1.1}
          isUpdate={props.isUpdate}
          onRelaxMaxRate={props.onClearMaxRate}
          onRelaxTier={() => props.onSelectDisplayTier('')}
          onRelaxQualityGate={() => props.onToggleQualityGate(false)}
          onSwitchRouteCost={() => props.onSelectStrategyGroup('route-cost')}
          canSwitchRouteCost={canSwitchRouteCost}
        />
      </div>
    </div>
  )
}
