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
  RouterProvider,
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'

import { SidebarProvider } from '@/components/ui/sidebar'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { AppHeader } from '../components/app-header'

vi.mock('@/hooks/use-top-nav-links', () => ({
  useTopNavLinks: () => [],
}))

vi.mock('@/hooks/use-notifications', () => ({
  useNotifications: () => ({
    popoverOpen: false,
    setPopoverOpen: vi.fn(),
    unreadCount: 0,
    activeTab: 'notice',
    setActiveTab: vi.fn(),
    notice: '',
    announcements: [],
    loading: false,
  }),
}))

afterEach(() => {
  useAuthStore.getState().auth.reset('idle')
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
})

describe('AppHeader balance display', () => {
  test('renders current user credit balance in 2-decimal 积分 near profile with zero $', async () => {
    useSystemConfigStore.getState().setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'USD' },
    })
    useAuthStore.getState().auth.setBundle({
      access_token: 'tok',
      token_type: 'Bearer',
      access_expires_at: 1_900_000_000,
      user: {
        id: 1,
        username: 'alice',
        role: 1,
        quota: 5_000_000,
      },
      session: {
        sid: 'sid-1',
        current: true,
        login_method: 'password',
        ip: '127.0.0.1',
        user_agent: 'vitest',
        created_at: 1,
        last_active_at: 1,
        expires_at: 1_900_000_000,
      },
    })

    const root = createRootRoute()
    const indexRoute = createRoute({
      getParentRoute: () => root,
      path: '/',
      component: () => (
        <SidebarProvider>
          <AppHeader
            showTopNav={false}
            showSearch={false}
            showNotifications={false}
            showConfigDrawer={false}
          />
        </SidebarProvider>
      ),
    })
    const walletRoute = createRoute({
      getParentRoute: () => root,
      path: '/wallet',
      component: () => <div>wallet</div>,
    })
    const router = createRouter({
      routeTree: root.addChildren([indexRoute, walletRoute]),
      history: createMemoryHistory({ initialEntries: ['/'] }),
    })
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )

    const balance = await screen.findByText('10.00 积分')
    expect(balance).toBeVisible()
    expect(document.body.textContent).not.toContain('$')
    client.clear()
  })
})
