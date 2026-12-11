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
import { AlertTriangle, RefreshCw, ShieldAlert, Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

import {
  convertOfficialPriceRange,
  FAMILY_OPTIONS,
  formatPreviewBand,
  formatRetailRate,
  MODALITY_OPTIONS,
  parseClipReasons,
} from '../lib/key-selection'
import type {
  KeySelectionFamily,
  KeySelectionModality,
  RatePreviewResponse,
} from '../types'

export interface KeySelectionPreviewPanelProps {
  group: string
  isDirect: boolean
  modality: KeySelectionModality
  family: KeySelectionFamily
  displayTier: string
  maxRate: string
  qualityGate: boolean
  customModelsCount: number
  tierCalibrationReady: boolean
  tierCalibrationNotice: string
  priceMode: boolean
  onTogglePriceMode: () => void
  sampleModel: string
  sampleModelOptions: readonly string[]
  onSampleModelChange: (model: string) => void
  preview: RatePreviewResponse | null | undefined
  isPreviewLoading: boolean
  isPreviewError: boolean
  defaultMarkup: number
  isUpdate: boolean
  onRelaxMaxRate: () => void
  onRelaxTier: () => void
  onRelaxQualityGate: () => void
  onSwitchRouteCost: () => void
  canSwitchRouteCost: boolean
}

function getStatusBadgeMeta(
  status: RatePreviewResponse['status'] | undefined,
  t: (key: string) => string
): {
  variant: 'secondary' | 'warning' | 'destructive'
  label: string
  className: string
} {
  if (status === 'available') {
    return {
      variant: 'secondary',
      label: t('Available'),
      className:
        'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
    }
  }
  if (status === 'degraded') {
    return {
      variant: 'warning',
      label: t('Tight Margin'),
      className: '',
    }
  }
  return {
    variant: 'destructive',
    label: t('Unavailable'),
    className: '',
  }
}

export function KeySelectionPreviewPanel(props: KeySelectionPreviewPanelProps) {
  const { t } = useTranslation()
  const preview = props.preview ?? null
  const band = formatPreviewBand(preview, props.defaultMarkup)
  const status = preview?.status
  const statusMeta = getStatusBadgeMeta(status, t)
  const clip = parseClipReasons(preview?.clip_reasons)

  const priceView =
    band && preview
      ? convertOfficialPriceRange(
          preview.official_price_per_1m,
          Number(band.low),
          Number(band.high)
        )
      : null

  const modalityLabelKey =
    MODALITY_OPTIONS.find((item) => item.id === props.modality)?.labelKey ??
    props.modality
  const familyLabelKey =
    FAMILY_OPTIONS.find((item) => item.id === props.family)?.labelKey ??
    props.family

  const modalityText = props.isDirect
    ? t('Fixed by direct channel')
    : t(modalityLabelKey)
  const familyText = props.isDirect
    ? t('Fixed by direct channel')
    : t(familyLabelKey)

  let tierText = t('Unlimited')
  if (props.isDirect) {
    tierText = t('Not applicable')
  } else if (!props.tierCalibrationReady) {
    tierText = props.tierCalibrationNotice || t('Tier calibration pending')
  } else if (props.displayTier) {
    tierText = props.displayTier
  }

  let rateLimitText = t('Unlimited')
  if (props.isDirect) {
    rateLimitText = t('Not applicable')
  } else if (props.maxRate.trim()) {
    rateLimitText = `≤ ${props.maxRate.trim()}x`
  }

  let coverageText = t('Dynamic scope matching')
  if (props.isDirect) {
    coverageText = t('Direct channel configuration')
  } else if (props.customModelsCount > 0) {
    coverageText = t('{{count}} custom model(s)', {
      count: props.customModelsCount,
    })
  }

  const showClearMaxRate =
    !props.isDirect &&
    (clip.clippedByMaxRate || props.maxRate.trim().length > 0)
  const showClearTier =
    !props.isDirect &&
    (clip.clippedByTier || props.displayTier.trim().length > 0)
  const showDisableQualityGate =
    !props.isDirect && (clip.clippedByQualityGate || props.qualityGate)
  const showSwitchCost =
    !props.isDirect && props.canSwitchRouteCost && props.group !== 'route-cost'

  const renderMainMetric = () => {
    if (props.isPreviewLoading && !preview) {
      return (
        <div className='space-y-1'>
          <div className='text-muted-foreground text-xl font-semibold'>
            {t('Calculating...')}
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('(Not a billing commitment)')}
          </p>
        </div>
      )
    }

    if (!preview || preview.status === 'unavailable' || !band) {
      return (
        <div className='space-y-1'>
          <div className='text-destructive text-2xl font-bold tracking-tight'>
            {t('Unavailable')}
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('No matching candidates under current filters')}
          </p>
        </div>
      )
    }

    if (props.priceMode) {
      if (priceView) {
        return (
          <div className='space-y-2'>
            <div className='grid grid-cols-2 gap-2'>
              <div className='bg-muted/50 rounded-lg border px-3 py-2'>
                <div className='text-muted-foreground text-[11px]'>
                  {t('Input / 1M tokens')}
                </div>
                <div className='font-mono text-sm font-semibold tabular-nums'>
                  {priceView.inputRange}
                </div>
              </div>
              <div className='bg-muted/50 rounded-lg border px-3 py-2'>
                <div className='text-muted-foreground text-[11px]'>
                  {t('Output / 1M tokens')}
                </div>
                <div className='font-mono text-sm font-semibold tabular-nums'>
                  {priceView.outputRange}
                </div>
              </div>
            </div>
            <p className='text-muted-foreground text-xs'>
              {t('Estimated from retail range × official base price')}{' '}
              <span>{t('(Not a billing commitment)')}</span>
            </p>
          </div>
        )
      }

      return (
        <div className='space-y-1'>
          <div
            data-testid='price-unavailable-text'
            className='text-xl font-bold tracking-tight'
          >
            {t('Unable to convert')}
          </div>
          <p className='text-muted-foreground text-xs'>
            {t('Official base price unavailable for this model')}{' '}
            <span>{t('(Not a billing commitment)')}</span>
          </p>
        </div>
      )
    }

    return (
      <div className='space-y-1'>
        <div className='flex flex-wrap items-baseline gap-2'>
          <span
            data-testid='retail-rate-band'
            className='font-mono text-2xl font-bold tracking-tight tabular-nums'
          >
            {band.text}
          </span>
          <span className='text-muted-foreground text-xs'>
            {t('(Not a billing commitment)')}
          </span>
        </div>
        {preview.estimated_rate != null && (
          <p className='text-muted-foreground text-xs'>
            {t('First hop ~{{rate}}x', {
              rate: formatRetailRate(preview.estimated_rate),
            })}
            {!preview.has_backup && (
              <span> · {t('No backup node under current conditions')}</span>
            )}
          </p>
        )}
      </div>
    )
  }

  return (
    <aside
      aria-label={t('Live Retail Rate Preview')}
      className='flex flex-col gap-4'
    >
      <div
        data-testid='rate-hero-box'
        data-status={status ?? 'loading'}
        className='zz-rate-hero space-y-3 rounded-xl border p-4 shadow-xs'
      >
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-2'>
            <Sparkles className='text-primary size-4' aria-hidden='true' />
            <span className='text-sm font-semibold'>
              {props.priceMode
                ? t('Estimated Price')
                : t('Estimated Retail Rate')}
            </span>
          </div>
          <Button
            type='button'
            variant='outline'
            size='sm'
            className='h-7 px-2.5 text-xs'
            onClick={props.onTogglePriceMode}
          >
            <RefreshCw className='mr-1 size-3' aria-hidden='true' />
            {props.priceMode ? t('Switch to rate') : t('Switch to price')}
          </Button>
        </div>

        {preview && (
          <div className='flex items-center gap-2'>
            <Badge
              variant={statusMeta.variant}
              className={statusMeta.className}
            >
              {statusMeta.label}
            </Badge>
            {props.isPreviewLoading && (
              <span className='text-muted-foreground text-xs'>
                {t('Refreshing...')}
              </span>
            )}
          </div>
        )}

        {renderMainMetric()}

        <div className='border-border/60 space-y-2 border-t pt-3'>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-muted-foreground text-xs font-medium'>
              {t('Preview Model')}
            </span>
            <Select
              value={props.sampleModel}
              onValueChange={(value) => {
                if (value) props.onSampleModelChange(value)
              }}
            >
              <SelectTrigger
                aria-label={t('Preview Model')}
                size='sm'
                className='h-7 max-w-[190px] font-mono text-xs'
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {props.sampleModelOptions.map((modelId) => (
                  <SelectItem
                    key={modelId}
                    value={modelId}
                    className='font-mono text-xs'
                  >
                    {modelId}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className='flex flex-wrap gap-1.5'>
            {props.sampleModelOptions.slice(0, 4).map((modelId) => (
              <Button
                key={modelId}
                type='button'
                variant={props.sampleModel === modelId ? 'secondary' : 'ghost'}
                size='sm'
                className={cn(
                  'h-6 rounded-full px-2 font-mono text-[11px]',
                  props.sampleModel === modelId &&
                    'border-primary/40 border font-semibold'
                )}
                onClick={() => props.onSampleModelChange(modelId)}
              >
                {modelId}
              </Button>
            ))}
          </div>
        </div>

        {props.isPreviewError && !preview && (
          <div className='border-warning/40 bg-warning/10 text-warning rounded-lg border px-3 py-2 text-xs'>
            {t('Rate preview temporarily unavailable')}
          </div>
        )}

        {status === 'degraded' && (
          <div
            role='status'
            className='border-warning/40 bg-warning/10 space-y-2 rounded-lg border p-3 text-xs'
          >
            <div className='text-warning flex items-start gap-2 font-medium'>
              <AlertTriangle
                className='mt-0.5 size-3.5 shrink-0'
                aria-hidden='true'
              />
              <span>
                {t(
                  'Available now, but price margin is tight or backup nodes are limited.'
                )}
              </span>
            </div>
            {(showClearMaxRate || showClearTier || showDisableQualityGate) && (
              <div className='flex flex-wrap gap-1.5'>
                {showClearMaxRate && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    className='h-7 px-2 text-xs'
                    onClick={props.onRelaxMaxRate}
                  >
                    {t('Clear Max Rate')}
                  </Button>
                )}
                {showClearTier && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    className='h-7 px-2 text-xs'
                    onClick={props.onRelaxTier}
                  >
                    {t('Clear Tier Filter')}
                  </Button>
                )}
                {showDisableQualityGate && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    className='h-7 px-2 text-xs'
                    onClick={props.onRelaxQualityGate}
                  >
                    {t('Disable Quality Guard')}
                  </Button>
                )}
              </div>
            )}
          </div>
        )}

        {status === 'unavailable' && (
          <div
            role='alert'
            className='border-destructive/40 bg-destructive/10 space-y-2 rounded-lg border p-3 text-xs'
          >
            <div className='text-destructive flex items-start gap-2 font-medium'>
              <ShieldAlert
                className='mt-0.5 size-3.5 shrink-0'
                aria-hidden='true'
              />
              <span>
                {props.isUpdate
                  ? t(
                      'No available group under current filters. Saving is allowed, or relax filters below.'
                    )
                  : t(
                      'No available group under current filters. Relax filters before creating.'
                    )}
              </span>
            </div>
            {clip.clippedByPoolCap && (
              <p className='text-muted-foreground'>
                {t(
                  'Pool capacity cap reached under current constraints; try switching strategy or model family.'
                )}
              </p>
            )}
            <div className='flex flex-wrap gap-1.5'>
              {showClearMaxRate && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  className='h-7 px-2 text-xs'
                  onClick={props.onRelaxMaxRate}
                >
                  {t('Clear Max Rate')}
                </Button>
              )}
              {showClearTier && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  className='h-7 px-2 text-xs'
                  onClick={props.onRelaxTier}
                >
                  {t('Clear Tier Filter')}
                </Button>
              )}
              {showDisableQualityGate && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  className='h-7 px-2 text-xs'
                  onClick={props.onRelaxQualityGate}
                >
                  {t('Disable Quality Guard')}
                </Button>
              )}
              {showSwitchCost && (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  className='h-7 px-2 text-xs'
                  onClick={props.onSwitchRouteCost}
                >
                  {t('Switch to route-cost')}
                </Button>
              )}
            </div>
          </div>
        )}
      </div>

      <div
        data-testid='scope-summary-card'
        className='zz-workbench-card space-y-3 rounded-xl border p-4 text-xs shadow-xs'
      >
        <div className='flex items-center justify-between gap-2'>
          <span className='text-sm font-semibold'>
            {t('Effective Scope Summary')}
          </span>
          <Badge variant='outline' className='font-mono'>
            {props.group}
          </Badge>
        </div>

        <dl className='grid grid-cols-2 gap-2.5'>
          <div>
            <dt className='text-muted-foreground'>{t('Modality')}</dt>
            <dd className='mt-0.5 font-medium'>{modalityText}</dd>
          </div>
          <div>
            <dt className='text-muted-foreground'>{t('Model Family')}</dt>
            <dd className='mt-0.5 font-medium'>{familyText}</dd>
          </div>
          <div>
            <dt className='text-muted-foreground'>{t('Display Tier')}</dt>
            <dd className='mt-0.5 font-mono font-medium'>{tierText}</dd>
          </div>
          <div>
            <dt className='text-muted-foreground'>{t('Max Retail Rate')}</dt>
            <dd className='mt-0.5 font-mono font-medium'>{rateLimitText}</dd>
          </div>
        </dl>

        <div className='border-border/60 text-muted-foreground border-t pt-2.5'>
          {coverageText}
        </div>
      </div>
    </aside>
  )
}
