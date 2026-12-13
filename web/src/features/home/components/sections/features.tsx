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
  Activity,
  BadgeCheck,
  Coins,
  Fingerprint,
  Gauge,
  Layers,
  RefreshCw,
  ShieldAlert,
  SlidersHorizontal,
} from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { cn } from '@/lib/utils'

interface FeaturesProps {
  className?: string
}

interface PainPointCard {
  id: string
  num: string
  painKey: string
  titleKey: string
  descKey: string
  icon: ReactNode
  visual: ReactNode
}

export function Features(props: FeaturesProps) {
  const { t } = useTranslation()

  const cards: PainPointCard[] = [
    {
      id: 'cheapest-model',
      num: '01',
      painKey: 'Pain Point: Blindly paying high markups on a single relay',
      titleKey: 'Cheapest Model Discovery',
      descKey:
        'Aggregates live effective rates across upstream relays and automatically routes every request to the lowest-cost healthy channel within your policy cap.',
      icon: <Coins className='text-primary size-4' />,
      visual: (
        <div className='border-border/70 bg-muted/35 mt-5 space-y-2 rounded-xl border p-3.5 font-mono text-xs'>
          <div className='flex items-center justify-between'>
            <span className='text-muted-foreground'>relay-a · claude-4</span>
            <span className='text-muted-foreground line-through'>0.85x</span>
          </div>
          <div className='flex items-center justify-between'>
            <span className='text-muted-foreground'>relay-b · claude-4</span>
            <span className='text-muted-foreground'>0.42x</span>
          </div>
          <div className='border-primary/35 bg-primary/10 flex items-center justify-between rounded-lg border px-2.5 py-1.5'>
            <span className='text-foreground font-semibold'>
              relay-c · {t('Auto Selected')}
            </span>
            <span className='text-primary font-bold'>0.18x ✓</span>
          </div>
        </div>
      ),
    },
    {
      id: 'degradation-detection',
      num: '02',
      painKey: 'Pain Point: Silent model downgrades and weak reasoning',
      titleKey: 'Anti-Degradation Detection',
      descKey:
        'Runs continuous coding, math, and thinking-chain probes against upstream pools, automatically quarantining degraded nodes before they reach your prompts.',
      icon: <ShieldAlert className='text-primary size-4' />,
      visual: (
        <div className='mt-5 grid grid-cols-2 gap-2.5 font-mono text-xs'>
          <div className='border-destructive/30 bg-destructive/10 rounded-xl border p-3'>
            <div className='text-destructive font-semibold'>
              {t('Quarantined')}
            </div>
            <div className='text-foreground mt-1 text-base font-bold tabular-nums'>
              41 / 100
            </div>
            <div className='text-muted-foreground mt-0.5 text-[11px]'>
              {t('Shallow thinking')}
            </div>
          </div>
          <div className='rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-3'>
            <div className='font-semibold text-emerald-700 dark:text-emerald-400'>
              {t('Full-Blood Pass')}
            </div>
            <div className='text-foreground mt-1 text-base font-bold tabular-nums'>
              98 / 100
            </div>
            <div className='text-muted-foreground mt-0.5 text-[11px]'>
              {t('Intact reasoning')}
            </div>
          </div>
        </div>
      ),
    },
    {
      id: 'fingerprint-check',
      num: '03',
      painKey: 'Pain Point: Bait-and-switch disguised or spoofed models',
      titleKey: 'Model Fingerprint Verification',
      descKey:
        'Verifies model identity through multi-signal response and behavioral fingerprints, blocking disguised cheaper models masquerading as flagship endpoints.',
      icon: <Fingerprint className='text-primary size-4' />,
      visual: (
        <div className='border-border/70 bg-muted/35 mt-5 space-y-2 rounded-xl border p-3.5 text-xs'>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-muted-foreground font-mono'>
              {t('Declared')}: gpt-5.4
            </span>
            <span className='text-destructive bg-destructive/10 rounded px-2 py-0.5 font-mono text-[11px] font-medium'>
              {t('Spoof Blocked')}
            </span>
          </div>
          <div className='border-border/60 flex items-center justify-between gap-2 border-t pt-2'>
            <span className='text-foreground font-mono font-medium'>
              {t('Fingerprint')}: #fp-verified
            </span>
            <span className='inline-flex items-center gap-1 rounded bg-emerald-500/15 px-2 py-0.5 font-mono text-[11px] font-semibold text-emerald-700 dark:text-emerald-400'>
              <BadgeCheck className='size-3.5' />
              {t('Genuine Model')}
            </span>
          </div>
        </div>
      ),
    },
    {
      id: 'instant-failover',
      num: '04',
      painKey: 'Pain Point: Broken streams, 502 errors, and wasted retries',
      titleKey: 'Instant Upstream Failover',
      descKey:
        'Detects upstream disconnects, 429 limits, and mid-stream drops in milliseconds, seamlessly hopping to healthy standby upstreams with error-refund protection.',
      icon: <RefreshCw className='text-primary size-4' />,
      visual: (
        <div className='border-border/70 bg-muted/35 mt-5 flex items-center justify-between gap-2 rounded-xl border p-3.5 font-mono text-xs'>
          <div className='border-destructive/35 bg-destructive/10 text-destructive rounded-lg border px-2.5 py-1.5 text-center'>
            <div className='font-semibold'>Node A</div>
            <div className='text-[10.5px]'>502 / Drop ✕</div>
          </div>
          <div className='flex flex-1 flex-col items-center px-1'>
            <span className='text-primary text-[10.5px] font-bold'>18ms ➔</span>
            <div className='bg-primary/40 mt-1 h-0.5 w-full' />
          </div>
          <div className='border-primary/40 bg-primary/10 text-foreground rounded-lg border px-2.5 py-1.5 text-center'>
            <div className='font-semibold'>Node B</div>
            <div className='text-primary text-[10.5px] font-semibold'>
              200 OK ✓
            </div>
          </div>
        </div>
      ),
    },
  ]

  const supportingItems = [
    {
      id: 'multi-protocol',
      icon: <Layers className='size-5' strokeWidth={1.6} />,
      titleKey: 'One Key, All Protocols',
      descKey:
        'Unified access across OpenAI Chat/Responses, Claude Messages, and Gemini native endpoints.',
    },
    {
      id: 'four-strategies',
      icon: <SlidersHorizontal className='size-5' strokeWidth={1.6} />,
      titleKey: 'Four Routing Strategies',
      descKey:
        'Switch between Lowest Cost, Full-Blood Quality, Low Latency, and Cache Affinity per API key.',
    },
    {
      id: 'price-cap',
      icon: <Gauge className='size-5' strokeWidth={1.6} />,
      titleKey: 'Rate Cap & Transparent Billing',
      descKey:
        'Lock maximum effective multiplier per token and get automatic protection on failed streams.',
    },
    {
      id: 'live-health',
      icon: <Activity className='size-5' strokeWidth={1.6} />,
      titleKey: 'Live Upstream Telemetry',
      descKey:
        'Inspect real-time TTFT, probe scores, and routing decisions directly in your console logs.',
    },
  ]

  return (
    <section
      className={cn('relative z-10 px-6 py-24 md:py-28', props.className)}
    >
      <div className='mx-auto max-w-6xl'>
        <AnimateInView className='mb-14 max-w-2xl'>
          <p className='text-primary mb-3 text-xs font-semibold tracking-[0.18em] uppercase'>
            {t('Core Capabilities')}
          </p>
          <h2 className='font-serif text-2xl leading-tight font-bold tracking-tight md:text-4xl'>
            {t('Built to Solve the Four Biggest Relay Pain Points')}
          </h2>
          <p className='text-muted-foreground mt-4 text-sm leading-relaxed md:text-base'>
            {t(
              'Ordinary relays blindly forward traffic and leave you with hidden markups, silent downgrades, fake models, and broken streams. Our routing engine guards every request.'
            )}
          </p>
        </AnimateInView>

        {/* 2x2 Bento Grid */}
        <div className='grid gap-5 md:grid-cols-2'>
          {cards.map((card, index) => (
            <AnimateInView
              key={card.id}
              delay={index * 80}
              animation='scale-in'
              className='border-border bg-card hover:border-primary/40 flex flex-col justify-between rounded-2xl border p-7 shadow-xs transition-colors duration-300'
            >
              <div>
                <div className='mb-4 flex items-center justify-between gap-3'>
                  <div className='flex items-center gap-2.5'>
                    <span className='border-border bg-muted text-muted-foreground flex size-7 items-center justify-center rounded-lg border font-mono text-[11px] font-semibold tabular-nums'>
                      {card.num}
                    </span>
                    <span className='bg-primary/10 text-primary flex size-7 items-center justify-center rounded-lg'>
                      {card.icon}
                    </span>
                  </div>
                  <span className='border-destructive/25 bg-destructive/10 text-destructive rounded-full border px-2.5 py-0.5 text-[11px] font-medium'>
                    {t(card.painKey)}
                  </span>
                </div>
                <h3 className='font-serif text-lg font-bold tracking-tight'>
                  {t(card.titleKey)}
                </h3>
                <p className='text-muted-foreground mt-2 text-sm leading-relaxed'>
                  {t(card.descKey)}
                </p>
              </div>
              {card.visual}
            </AnimateInView>
          ))}
        </div>

        {/* Supporting architecture pillars */}
        <div className='mt-14 grid grid-cols-1 gap-8 sm:grid-cols-2 md:grid-cols-4 md:gap-10'>
          {supportingItems.map((item, index) => (
            <AnimateInView
              key={item.id}
              delay={index * 80}
              animation='fade-up'
              className='flex flex-col items-start'
            >
              <div className='text-primary border-border bg-card mb-3 flex size-11 items-center justify-center rounded-xl border shadow-2xs'>
                {item.icon}
              </div>
              <h3 className='mb-1.5 text-sm font-semibold'>
                {t(item.titleKey)}
              </h3>
              <p className='text-muted-foreground text-xs leading-relaxed'>
                {t(item.descKey)}
              </p>
            </AnimateInView>
          ))}
        </div>
      </div>
    </section>
  )
}
