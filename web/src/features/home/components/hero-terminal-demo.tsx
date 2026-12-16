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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

interface RoutingScenario {
  id: 'cheapest' | 'degradation' | 'fingerprint' | 'failover'
  tabLabelKey: string
  badgeTextKey: string
  endpoint: string
  decisionLabelKey: string
  summaryKey: string
  traces: readonly {
    key: string
    valueKey: string
    tone: 'neutral' | 'primary' | 'success' | 'danger'
  }[]
  responseJson: readonly {
    field: string
    value: string
  }[]
  latencyMs: number
  metricLabelKey: string
  metricValue: string
}

const SCENARIOS: readonly RoutingScenario[] = [
  {
    id: 'cheapest',
    tabLabelKey: 'Lowest Cost',
    badgeTextKey: 'Price Hunter',
    endpoint: '/v1/messages · claude-sonnet-4',
    decisionLabelKey: 'Selected Lowest Verified Rate',
    summaryKey:
      'Scanned 18 upstream pools and locked onto 0.18x (78% below market average).',
    traces: [
      { key: 'relay-pool-a', valueKey: '0.85x · skipped', tone: 'neutral' },
      { key: 'relay-pool-b', valueKey: '0.42x · skipped', tone: 'neutral' },
      {
        key: 'relay-pool-c',
        valueKey: '0.18x · verified cheapest ✓',
        tone: 'primary',
      },
    ],
    responseJson: [
      { field: '"route_strategy"', value: '"lowest-cost"' },
      { field: '"selected_rate"', value: '"0.18x"' },
      { field: '"status"', value: '"200 OK · full stream"' },
    ],
    latencyMs: 118,
    metricLabelKey: 'SAVED',
    metricValue: '78%',
  },
  {
    id: 'degradation',
    tabLabelKey: 'Anti-Degradation',
    badgeTextKey: 'Quality Guard',
    endpoint: '/v1/chat/completions · gpt-5.4',
    decisionLabelKey: 'Quarantined Degraded Pool',
    summaryKey:
      'Live reasoning probe blocked silent downgrade (score 41) and routed to full-blood node (98).',
    traces: [
      {
        key: 'pool-alpha',
        valueKey: 'probe 41/100 · degraded ✕',
        tone: 'danger',
      },
      {
        key: 'pool-beta',
        valueKey: 'probe 98/100 · full reasoning ✓',
        tone: 'success',
      },
    ],
    responseJson: [
      { field: '"quality_probe"', value: '"98 / 100 (full-blood)"' },
      { field: '"quarantined"', value: '["pool-alpha"]' },
      { field: '"reasoning"', value: '"intact · verified"' },
    ],
    latencyMs: 146,
    metricLabelKey: 'SCORE',
    metricValue: '98/100',
  },
  {
    id: 'fingerprint',
    tabLabelKey: 'Fingerprint Check',
    badgeTextKey: 'Authenticity',
    endpoint: '/v1/responses · claude-opus-4-6',
    decisionLabelKey: 'Rejected Spoofed Model',
    summaryKey:
      'Detected disguised lower-tier model behind upstream alias and switched to genuine node.',
    traces: [
      {
        key: 'upstream-x',
        valueKey: 'fp mismatch (disguised) ✕',
        tone: 'danger',
      },
      {
        key: 'upstream-y',
        valueKey: 'fp matched · genuine model ✓',
        tone: 'success',
      },
    ],
    responseJson: [
      { field: '"declared_model"', value: '"claude-opus-4-6"' },
      { field: '"fingerprint"', value: '"matched · genuine"' },
      { field: '"spoof_blocked"', value: 'true' },
    ],
    latencyMs: 134,
    metricLabelKey: 'VERIFIED',
    metricValue: '100%',
  },
  {
    id: 'failover',
    tabLabelKey: 'Instant Failover',
    badgeTextKey: 'Zero Drop',
    endpoint: '/v1/chat/completions · stream: true',
    decisionLabelKey: 'Switched Standby in 18ms',
    summaryKey:
      'Upstream A dropped mid-handshake; router hopped to standby B with automatic error refund guard.',
    traces: [
      {
        key: 'upstream-primary',
        valueKey: '502 reset · tripped ✕',
        tone: 'danger',
      },
      {
        key: 'upstream-standby',
        valueKey: 'failover 18ms · recovered ✓',
        tone: 'primary',
      },
    ],
    responseJson: [
      { field: '"failover_hops"', value: '1' },
      { field: '"switch_time_ms"', value: '18' },
      { field: '"billing_guard"', value: '"no double charge"' },
    ],
    latencyMs: 96,
    metricLabelKey: 'SWITCH',
    metricValue: '18ms',
  },
]

const CYCLE_INTERVAL_MS = 4800
const TRANSITION_MS = 180

interface HeroTerminalDemoProps {
  className?: string
}

function getToneClass(tone: RoutingScenario['traces'][number]['tone']): string {
  switch (tone) {
    case 'primary':
      return 'text-primary font-semibold'
    case 'success':
      return 'text-emerald-700 dark:text-emerald-400 font-semibold'
    case 'danger':
      return 'text-destructive font-semibold'
    default:
      return 'text-muted-foreground'
  }
}

export function HeroTerminalDemo(props: HeroTerminalDemoProps) {
  const { t } = useTranslation()
  const [activeIndex, setActiveIndex] = useState(0)
  const [transitioning, setTransitioning] = useState(false)
  const intervalRef = useRef<ReturnType<typeof setInterval>>(undefined)
  const timeoutRef = useRef<ReturnType<typeof setTimeout>>(undefined)

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    if (mq.matches) return

    intervalRef.current = setInterval(() => {
      setTransitioning(true)
      timeoutRef.current = setTimeout(() => {
        setActiveIndex((prev) => (prev + 1) % SCENARIOS.length)
        setTransitioning(false)
      }, TRANSITION_MS)
    }, CYCLE_INTERVAL_MS)

    return () => {
      if (intervalRef.current) clearInterval(intervalRef.current)
      if (timeoutRef.current) clearTimeout(timeoutRef.current)
    }
  }, [])

  const handleSelect = (index: number) => {
    if (index === activeIndex) return
    if (intervalRef.current) clearInterval(intervalRef.current)
    if (timeoutRef.current) clearTimeout(timeoutRef.current)
    setTransitioning(true)
    timeoutRef.current = setTimeout(() => {
      setActiveIndex(index)
      setTransitioning(false)
    }, TRANSITION_MS)
  }

  const scenario = SCENARIOS[activeIndex]

  return (
    <div className={cn('mx-auto w-full max-w-2xl', props.className)}>
      <div className='border-border bg-card/95 overflow-hidden rounded-2xl border shadow-[0_20px_50px_-24px_rgba(31,27,16,0.22)] backdrop-blur-sm dark:shadow-[0_24px_60px_-24px_rgba(0,0,0,0.75)]'>
        {/* Tab strip */}
        <div
          role='tablist'
          aria-label={t('Smart routing safeguards demo')}
          className='border-border bg-muted/40 flex items-center gap-1 overflow-x-auto border-b px-2.5 sm:px-3'
        >
          {SCENARIOS.map((item, index) => {
            const isActive = index === activeIndex
            return (
              <button
                key={item.id}
                type='button'
                role='tab'
                aria-selected={isActive}
                onClick={() => handleSelect(index)}
                className={cn(
                  'relative -mb-px shrink-0 border-b-2 px-2.5 py-2.5 text-xs font-medium whitespace-nowrap transition-colors sm:px-3',
                  isActive
                    ? 'border-primary text-primary font-semibold'
                    : 'text-muted-foreground hover:text-foreground border-transparent'
                )}
              >
                {t(item.tabLabelKey)}
              </button>
            )
          })}
          <div className='ml-auto hidden items-center gap-1.5 pr-2 sm:flex'>
            <span className='inline-block size-1.5 rounded-full bg-emerald-500' />
            <span className='text-muted-foreground font-mono text-[10px] tracking-wider uppercase'>
              200 ok
            </span>
          </div>
        </div>

        {/* Endpoint & safeguard header */}
        <div className='border-border/70 flex flex-wrap items-center justify-between gap-2 border-b px-5 py-3'>
          <div className='flex min-w-0 items-center gap-2.5'>
            <span className='bg-primary/15 text-primary rounded-md px-2 py-0.5 font-mono text-[10.5px] font-semibold tracking-wider'>
              {t(scenario.badgeTextKey)}
            </span>
            <code
              className={cn(
                'text-foreground/85 truncate font-mono text-xs transition-opacity duration-200',
                transitioning ? 'opacity-0' : 'opacity-100'
              )}
            >
              {scenario.endpoint}
            </code>
          </div>
          <span className='text-muted-foreground font-mono text-[11px]'>
            {t(scenario.decisionLabelKey)}
          </span>
        </div>

        {/* Fixed-height body so switching scenarios does not jump layout */}
        <div className='grid min-h-[372px] grid-rows-[1fr_auto] font-mono text-xs leading-relaxed'>
          {/* Routing trace & summary */}
          <div
            className={cn(
              'flex flex-col justify-between px-5 py-4 transition-opacity duration-200',
              transitioning ? 'opacity-0' : 'opacity-100'
            )}
          >
            <div>
              <span className='text-muted-foreground font-sans text-[10.5px] font-semibold tracking-[0.16em] uppercase'>
                {t('Routing Trace')}
              </span>
              <p className='text-foreground/85 mt-1.5 font-sans text-xs leading-relaxed'>
                {t(scenario.summaryKey)}
              </p>
              <div className='mt-3.5 space-y-2'>
                {scenario.traces.map((trace) => (
                  <div
                    key={trace.key}
                    className='border-border/60 bg-muted/35 flex items-center justify-between gap-3 rounded-lg border px-3 py-2'
                  >
                    <span className='text-foreground/80 truncate'>
                      {trace.key}
                    </span>
                    <span className={cn('shrink-0', getToneClass(trace.tone))}>
                      {t(trace.valueKey)}
                    </span>
                  </div>
                ))}
              </div>
            </div>
          </div>

          {/* Structured response proof */}
          <div className='border-border/70 bg-muted/30 border-t px-5 py-4'>
            <span className='text-muted-foreground font-sans text-[10.5px] font-semibold tracking-[0.16em] uppercase'>
              {t('Response Evidence')}
            </span>
            <div
              className={cn(
                'mt-2 space-y-1 transition-opacity duration-200',
                transitioning ? 'opacity-0' : 'opacity-100'
              )}
            >
              <div className='text-muted-foreground'>{'{'}</div>
              {scenario.responseJson.map((entry, idx) => (
                <div key={entry.field} className='pl-4'>
                  <span className='text-foreground/75'>{entry.field}</span>
                  <span className='text-muted-foreground'>: </span>
                  <span className='text-primary font-medium'>
                    {entry.value}
                  </span>
                  {idx < scenario.responseJson.length - 1 ? (
                    <span className='text-muted-foreground'>,</span>
                  ) : null}
                </div>
              ))}
              <div className='text-muted-foreground'>{'}'}</div>
            </div>
          </div>
        </div>

        {/* Footer telemetry bar */}
        <div className='border-border/70 bg-muted/40 text-muted-foreground flex items-center justify-between border-t px-5 py-2.5 text-[11px] tabular-nums'>
          <div className='flex items-center gap-3'>
            <span>
              <span className='font-mono'>{scenario.latencyMs}</span> ms
            </span>
            <span className='bg-border size-1 rounded-full' />
            <span>
              {t(scenario.metricLabelKey)}{' '}
              <strong className='text-primary font-mono'>
                {scenario.metricValue}
              </strong>
            </span>
          </div>
          <span className='font-mono text-[10px] tracking-wider uppercase'>
            smart-router · live
          </span>
        </div>
      </div>
    </div>
  )
}
