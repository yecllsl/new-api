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
import { KeyRound, PlugZap, ShieldCheck } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'

export function HowItWorks() {
  const { t } = useTranslation()

  const steps = [
    {
      id: 'create-key',
      num: '1',
      title: t('Create a Routed Key'),
      desc: t(
        'Pick your models and routing strategy — Lowest Cost, Full-Blood Quality, Low Latency, or Cache Affinity — in the Key Workbench.'
      ),
      icon: <KeyRound className='size-6' strokeWidth={1.6} />,
    },
    {
      id: 'swap-url',
      num: '2',
      title: t('Swap Your Base URL'),
      desc: t(
        'Plug into OpenAI, Claude, or Gemini SDKs, Claude Code, Cursor, or Cherry Studio with zero workflow changes.'
      ),
      icon: <PlugZap className='size-6' strokeWidth={1.6} />,
    },
    {
      id: 'autopilot',
      num: '3',
      title: t('Run on Autopilot'),
      desc: t(
        'Every request gets live price discovery, anti-degradation isolation, fingerprint verification, and instant failover.'
      ),
      icon: <ShieldCheck className='size-6' strokeWidth={1.6} />,
    },
  ]

  return (
    <section className='border-border relative z-10 border-t px-6 py-24 md:py-28'>
      <div className='mx-auto max-w-6xl'>
        <AnimateInView className='mb-16 text-center md:mb-20'>
          <p className='text-primary mb-3 text-xs font-semibold tracking-[0.18em] uppercase'>
            {t('How It Works')}
          </p>
          <h2 className='font-serif text-2xl font-bold tracking-tight md:text-3xl'>
            {t('Three Steps to Smarter Routing')}
          </h2>
        </AnimateInView>

        <div className='grid gap-8 md:grid-cols-3 md:gap-12'>
          {steps.map((step, i) => (
            <AnimateInView
              key={step.id}
              delay={i * 120}
              animation='fade-up'
              className='relative flex flex-col items-center text-center'
            >
              <div className='relative mb-6'>
                <div className='text-primary border-border bg-card flex size-16 items-center justify-center rounded-2xl border shadow-xs transition-colors'>
                  {step.icon}
                </div>
                <div className='bg-primary text-primary-foreground absolute -top-2 -right-2 flex size-6 items-center justify-center rounded-full text-xs font-bold'>
                  {step.num}
                </div>
              </div>
              <h3 className='mb-2 font-serif text-base font-bold'>
                {step.title}
              </h3>
              <p className='text-muted-foreground max-w-[270px] text-sm leading-relaxed'>
                {step.desc}
              </p>
            </AnimateInView>
          ))}
        </div>
      </div>
    </section>
  )
}
