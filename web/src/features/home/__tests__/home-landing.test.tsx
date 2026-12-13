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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ThemeProvider } from '@/context/theme-provider'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { Home } from '../index'

let client: QueryClient
let homeContentResponse: { success: boolean; data: string }

beforeEach(() => {
  window.localStorage.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useSystemConfigStore.getState().setLoading(false)
  homeContentResponse = { success: true, data: '' }
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })

  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/home_page_content') {
      return { data: homeContentResponse }
    }
    if (url === '/api/notice') {
      return { data: { success: true, data: '' } }
    }
    if (url === '/api/status') {
      return { data: { success: true, data: {} } }
    }
    return { data: { success: true, data: [] } }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  window.localStorage.clear()
  vi.restoreAllMocks()
})

async function renderHome() {
  const router = createRouter({
    routeTree: createRootRoute({ component: Home }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <ThemeProvider defaultTheme='light'>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </ThemeProvider>
  )
}

describe('Smart Dynamic Relay Router landing page', () => {
  it('renders all four core pain-point safeguards by default', async () => {
    await renderHome()

    expect(
      await screen.findByRole('heading', {
        name: /Stop Gambling on Unreliable AI Relays/i,
      })
    ).toBeInTheDocument()

    expect(
      screen.getByRole('heading', {
        name: 'Cheapest Model Discovery',
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('heading', {
        name: 'Anti-Degradation Detection',
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('heading', {
        name: 'Model Fingerprint Verification',
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('heading', {
        name: 'Instant Upstream Failover',
      })
    ).toBeInTheDocument()
  })

  it('switches routing safeguard scenarios when clicking terminal demo tabs', async () => {
    const user = userEvent.setup()
    await renderHome()

    const cheapestTab = await screen.findByRole('tab', { name: 'Lowest Cost' })
    const degradationTab = screen.getByRole('tab', { name: 'Anti-Degradation' })
    const fingerprintTab = screen.getByRole('tab', {
      name: 'Fingerprint Check',
    })
    const failoverTab = screen.getByRole('tab', { name: 'Instant Failover' })

    expect(cheapestTab).toHaveAttribute('aria-selected', 'true')
    expect(
      screen.getByText('Selected Lowest Verified Rate')
    ).toBeInTheDocument()

    await user.click(degradationTab)
    await waitFor(() => {
      expect(degradationTab).toHaveAttribute('aria-selected', 'true')
    })
    expect(screen.getByText('Quarantined Degraded Pool')).toBeInTheDocument()

    await user.click(fingerprintTab)
    await waitFor(() => {
      expect(fingerprintTab).toHaveAttribute('aria-selected', 'true')
    })
    expect(screen.getByText('Rejected Spoofed Model')).toBeInTheDocument()

    await user.click(failoverTab)
    await waitFor(() => {
      expect(failoverTab).toHaveAttribute('aria-selected', 'true')
    })
    expect(screen.getByText('Switched Standby in 18ms')).toBeInTheDocument()
  })

  it('shows guest CTAs when signed out and console CTAs when signed in', async () => {
    const view = await renderHome()

    const signUpBtns = await screen.findAllByRole('button', {
      name: /Get Started Free/i,
    })
    expect(signUpBtns[0].closest('a')).toHaveAttribute('href', '/sign-up')
    expect(
      screen.getByRole('button', { name: /Live Rate Directory/i }).closest('a')
    ).toHaveAttribute('href', 'https://www.vvzzs.com')
    view.unmount()

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'router-user',
      role: 1,
    })
    await renderHome()

    expect(
      (await screen.findByRole('button', { name: /Go to Dashboard/i })).closest(
        'a'
      )
    ).toHaveAttribute('href', '/dashboard')
    expect(
      screen.getByRole('button', { name: /Manage API Keys/i }).closest('a')
    ).toHaveAttribute('href', '/keys')
  })

  it('renders custom home_page_content instead of default landing when configured', async () => {
    homeContentResponse = {
      success: true,
      data: 'https://www.vvzzs.com',
    }
    await renderHome()

    const iframe = await screen.findByTitle('Custom Home Page')
    expect(iframe).toHaveAttribute('src', 'https://www.vvzzs.com')
    expect(
      screen.queryByRole('heading', {
        name: 'Cheapest Model Discovery',
      })
    ).not.toBeInTheDocument()
  })
})
