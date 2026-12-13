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
import { ArrowRight, ExternalLink } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'

interface CTAProps {
  className?: string
  isAuthenticated?: boolean
}

export function CTA(props: CTAProps) {
  const { t } = useTranslation()

  if (props.isAuthenticated) {
    return null
  }

  return (
    <section
      className={cn(
        'border-border relative z-10 overflow-hidden border-t px-6 py-24 md:py-28',
        props.className
      )}
    >
      {/* Warm gold ambient glow */}
      <div
        aria-hidden
        className='pointer-events-none absolute inset-0 -z-10 opacity-40 dark:opacity-30'
        style={{
          background: [
            'radial-gradient(ellipse 50% 50% at 30% 50%, color-mix(in srgb, var(--primary) 22%, transparent) 0%, transparent 72%)',
            'radial-gradient(ellipse 40% 40% at 70% 45%, color-mix(in srgb, var(--destructive) 8%, transparent) 0%, transparent 70%)',
          ].join(', '),
        }}
      />

      <AnimateInView
        className='mx-auto max-w-2xl text-center'
        animation='scale-in'
      >
        <h2 className='font-serif text-2xl leading-tight font-bold tracking-tight md:text-4xl'>
          {t('Stop Paying for Degraded, Spoofed, or Broken Relays')}
        </h2>
        <p className='text-muted-foreground mx-auto mt-5 max-w-lg text-sm leading-relaxed md:text-base'>
          {t(
            'Create your account and unlock automatic lowest-price routing, verified genuine models, and instant failover with a single API key.'
          )}
        </p>
        <div className='mt-8 flex flex-wrap items-center justify-center gap-3'>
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
            render={
              <a
                href='https://www.vvzzs.com'
                target='_blank'
                rel='noopener noreferrer'
              />
            }
          >
            {t('Browse Public Rate Directory')}
            <ExternalLink className='ml-1.5 size-3.5' />
          </Button>
        </div>
      </AnimateInView>
    </section>
  )
}
