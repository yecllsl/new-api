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
import { Link } from '@tanstack/react-router'
import { ArrowRight, ExternalLink, KeyRound, ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

import { HeroTerminalDemo } from '../hero-terminal-demo'

interface HeroProps {
  className?: string
  isAuthenticated?: boolean
}

const SUPPORTED_CLIENTS = [
  { id: 'claude-code', label: 'Claude Code' },
  { id: 'cursor', label: 'Cursor' },
  { id: 'cherry-studio', label: 'Cherry Studio' },
  { id: 'cc-switch', label: 'CC Switch' },
  { id: 'multi-sdk', label: 'OpenAI / Claude / Gemini SDK' },
] as const

export function Hero(props: HeroProps) {
  const { t } = useTranslation()

  return (
    <section
      className={cn(
        'relative z-10 overflow-hidden px-6 pt-24 pb-16 md:pt-32 md:pb-24 lg:pt-36 lg:pb-28',
        props.className
      )}
    >
      {/* Warm antique-gold and subtle cinnabar-seal radial glow */}
      <div
        aria-hidden
        className='pointer-events-none absolute inset-0 -z-10 opacity-45 dark:opacity-35'
        style={{
          background: [
            'radial-gradient(ellipse 60% 50% at 18% 18%, color-mix(in srgb, var(--primary) 20%, transparent) 0%, transparent 72%)',
            'radial-gradient(ellipse 45% 40% at 82% 16%, color-mix(in srgb, var(--destructive) 8%, transparent) 0%, transparent 70%)',
            'radial-gradient(ellipse 45% 35% at 45% 84%, color-mix(in srgb, var(--primary) 12%, transparent) 0%, transparent 70%)',
          ].join(', '),
        }}
      />
      {/* Subtle architectural grid */}
      <div
        aria-hidden
        className='absolute inset-0 -z-10 bg-[linear-gradient(to_right,var(--border)_1px,transparent_1px),linear-gradient(to_bottom,var(--border)_1px,transparent_1px)] [mask-image:radial-gradient(ellipse_62%_52%_at_50%_30%,black_20%,transparent_100%)] bg-[size:4rem_4rem] opacity-[0.14]'
      />

      <div className='mx-auto grid max-w-6xl grid-cols-1 items-start gap-12 lg:grid-cols-12 lg:gap-10'>
        {/* Left column: Value proposition, pain-point pitch, CTAs, client compatibility */}
        <div className='flex flex-col items-start text-left lg:col-span-6'>
          <div
            className='landing-animate-fade-up border-primary/25 bg-primary/10 text-primary mb-5 inline-flex items-center gap-2 rounded-full border px-3.5 py-1.5 text-xs font-semibold opacity-0 shadow-xs'
            style={{ animationDelay: '0ms' }}
          >
            <span className='relative flex size-2'>
              <span className='bg-primary absolute inline-flex h-full w-full animate-ping rounded-full opacity-70' />
              <span className='bg-primary relative inline-flex size-2 rounded-full' />
            </span>
            <span>{t('Smart Dynamic Relay Router')}</span>
          </div>

          <h1
            className='landing-animate-fade-up font-serif text-[clamp(2.15rem,4.3vw,3.15rem)] leading-[1.18] font-bold tracking-tight'
            style={{ animationDelay: '60ms' }}
          >
            {t('Stop Gambling on Unreliable AI Relays')}
            <br />
            <span className='from-primary via-primary bg-gradient-to-r to-amber-700 bg-clip-text text-transparent dark:to-amber-200'>
              {t('One API, Always Cheapest, Genuine & Unbreakable')}
            </span>
          </h1>

          <p
            className='landing-animate-fade-up text-muted-foreground mt-5 max-w-xl text-base leading-relaxed opacity-0 md:text-[15.5px]'
            style={{ animationDelay: '120ms' }}
          >
            {t(
              'Automatic lowest-price discovery across relays, continuous anti-degradation probing, model fingerprint verification, and millisecond upstream failover — built to eliminate the four biggest headaches of ordinary AI relays.'
            )}
          </p>

          <div
            className='landing-animate-fade-up mt-8 flex flex-wrap items-center gap-3 opacity-0'
            style={{ animationDelay: '180ms' }}
          >
            {props.isAuthenticated ? (
              <>
                <Button
                  className='group h-11 rounded-xl px-5 text-sm font-semibold'
                  render={<Link to='/dashboard' />}
                >
                  {t('Go to Dashboard')}
                  <ArrowRight className='ml-1.5 size-4 transition-transform duration-200 group-hover:translate-x-0.5' />
                </Button>
                <Button
                  variant='outline'
                  className='border-border hover:bg-muted h-11 rounded-xl px-5 text-sm font-medium'
                  render={<Link to='/keys' />}
                >
                  <KeyRound className='mr-1.5 size-4' />
                  {t('Manage API Keys')}
                </Button>
                <Button
                  variant='outline'
                  className='border-border hover:bg-muted h-11 rounded-xl px-5 text-sm font-medium'
                  render={
                    <a
                      href='https://www.vvzzs.com'
                      target='_blank'
                      rel='noopener noreferrer'
                    />
                  }
                >
                  {t('Live Rate Directory')}
                  <ExternalLink className='ml-1.5 size-3.5' />
                </Button>
              </>
            ) : (
              <>
                <Button
                  className='group h-11 rounded-xl px-5 text-sm font-semibold'
                  render={<Link to='/sign-up' />}
                >
                  {t('Get Started Free')}
                  <ArrowRight className='ml-1.5 size-4 transition-transform duration-200 group-hover:translate-x-0.5' />
                </Button>
                <Button
                  variant='outline'
                  className='border-border hover:bg-muted h-11 rounded-xl px-5 text-sm font-medium'
                  render={<Link to='/sign-in' />}
                >
                  {t('Sign in')}
                </Button>
                <Button
                  variant='outline'
                  className='border-border hover:bg-muted h-11 rounded-xl px-5 text-sm font-medium'
                  render={
                    <a
                      href='https://www.vvzzs.com'
                      target='_blank'
                      rel='noopener noreferrer'
                    />
                  }
                >
                  {t('Live Rate Directory')}
                  <ExternalLink className='ml-1.5 size-3.5' />
                </Button>
              </>
            )}
          </div>

          {/* Client & SDK compatibility strip */}
          <div
            className='landing-animate-fade-up mt-10 w-full max-w-xl opacity-0'
            style={{ animationDelay: '240ms' }}
          >
            <div className='mb-3 flex items-center gap-2'>
              <ShieldCheck className='text-primary size-3.5 shrink-0' />
              <span className='text-muted-foreground text-[11px] font-semibold tracking-[0.12em] uppercase'>
                {t('Drop-in Compatibility With Your Existing Tools')}
              </span>
            </div>
            <div className='flex flex-wrap items-center gap-2'>
              {SUPPORTED_CLIENTS.map((client) => (
                <span
                  key={client.id}
                  className='border-border bg-card/80 text-foreground/85 rounded-full border px-3.5 py-1.5 text-xs font-medium shadow-2xs'
                >
                  {client.label}
                </span>
              ))}
            </div>
          </div>
        </div>

        {/* Right column: Interactive routing telemetry & 4-safeguard demo */}
        <div
          className='landing-animate-fade-up flex w-full justify-center opacity-0 lg:col-span-6'
          style={{ animationDelay: '300ms' }}
        >
          <HeroTerminalDemo className='mt-4 lg:mt-0' />
        </div>
      </div>
    </section>
  )
}
