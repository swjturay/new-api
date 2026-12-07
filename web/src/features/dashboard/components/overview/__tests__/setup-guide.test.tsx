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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { OverviewDashboard } from '../overview-dashboard'

const storageKey = 'dashboard_overview_setup_guide_expanded'
let client: QueryClient
let keyLookupError: Error | null

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  window.localStorage.clear()
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'dashboard-user',
    role: 1,
    quota: 1000000,
    used_quota: 1000,
    request_count: 1,
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  keyLookupError = null
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    switch (url) {
      case '/api/token/?p=1&size=10':
        if (keyLookupError) throw keyLookupError
        return {
          data: {
            success: true,
            data: {
              items: [{ id: 1, name: 'App key', key: 'masked', status: 1 }],
            },
          },
        }
      case '/api/status':
        return {
          data: {
            data: {
              api_info_enabled: false,
              announcements_enabled: false,
              faq_enabled: false,
              uptime_kuma_enabled: false,
            },
          },
        }
      case '/api/user/models':
        return { data: { success: true, data: ['gpt-4o-mini'] } }
      case '/api/data/self':
        return { data: { success: true, data: [] } }
      case '/api/subscription/self':
        return {
          data: {
            success: true,
            data: {
              billing_preference: 'subscription_first',
              subscriptions: [],
              all_subscriptions: [],
            },
          },
        }
      default:
        throw new Error(`Unexpected dashboard request: ${url}`)
    }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  window.localStorage.clear()
})

async function renderOverview() {
  const router = createRouter({
    routeTree: createRootRoute({ component: OverviewDashboard }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

describe('overview setup guide', () => {
  it('shows usage first and only a header entry when setup is complete', async () => {
    await renderOverview()

    const toggle = await screen.findByRole('button', { name: 'Setup guide' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.getAllByRole('heading').map((heading) => heading.textContent)
    ).toEqual(['Overview', 'Usage at a glance'])
    expect(screen.queryByText('Setup guide complete')).not.toBeInTheDocument()
    expect(screen.queryByText('Setup progress: 3/3')).not.toBeInTheDocument()
    for (const name of ['API Keys', 'Channels', 'Usage Logs', 'Pricing']) {
      expect(screen.queryByRole('button', { name })).not.toBeInTheDocument()
    }
    const panel = document.querySelector(
      `[id="${toggle.getAttribute('aria-controls')}"]`
    )
    expect(panel).toBeInTheDocument()
    expect(panel).not.toBeVisible()
  })

  it('toggles the completed guide with the keyboard and restores focus after hiding it', async () => {
    const user = userEvent.setup()
    await renderOverview()
    const toggle = await screen.findByRole('button', { name: 'Setup guide' })

    await user.tab()
    expect(toggle).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    expect(
      document.querySelector(`[id="${toggle.getAttribute('aria-controls')}"]`)
    ).toBeVisible()
    expect(
      screen.getByRole('heading', {
        name: 'Build on your API gateway in minutes',
      })
    ).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /^API Keys/ })).toBeVisible()
    )

    await user.keyboard(' ')
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(toggle).toHaveFocus()
    await user.click(toggle)
    await user.click(screen.getByRole('button', { name: 'Hide setup guide' }))
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    expect(toggle).toHaveFocus()
  })

  it('restores the completed guide preference after remounting', async () => {
    const user = userEvent.setup()
    const first = await renderOverview()
    await user.click(await screen.findByRole('button', { name: 'Setup guide' }))
    first.unmount()

    const second = await renderOverview()
    expect(
      await screen.findByRole('button', { name: 'Setup guide' })
    ).toHaveAttribute('aria-expanded', 'true')
    await user.click(screen.getByRole('button', { name: 'Hide setup guide' }))
    second.unmount()

    await renderOverview()
    expect(
      await screen.findByRole('button', { name: 'Setup guide' })
    ).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('Setup guide complete')).not.toBeInTheDocument()
  })

  it('keeps the existing progress banner when an incomplete guide is manually collapsed', async () => {
    const user = userEvent.setup()
    useAuthStore
      .getState()
      .auth.setUser({ id: 1, username: 'new-user', role: 1 })
    await renderOverview()

    await user.click(
      await screen.findByRole('button', { name: 'Hide setup guide' })
    )
    expect(screen.getByText('Setup progress: 1/3')).toBeVisible()
    expect(
      screen.getByText('Setup guide is collapsed. Expand it anytime.')
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'API Keys' })).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Setup guide' })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Show setup guide' }))
    expect(
      screen.getByRole('button', { name: 'Hide setup guide' })
    ).toBeVisible()
  })

  it('removes the collapsed progress banner when the remaining setup step completes', async () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'dashboard-user',
      role: 1,
      quota: 1000000,
    })
    window.localStorage.setItem(storageKey, 'collapsed')
    await renderOverview()
    expect(await screen.findByText('Setup progress: 2/3')).toBeVisible()

    act(() => {
      useAuthStore.getState().auth.setUser({
        id: 1,
        username: 'dashboard-user',
        role: 1,
        quota: 1000000,
        request_count: 1,
      })
    })
    expect(
      await screen.findByRole('button', { name: 'Setup guide' })
    ).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText(/Setup progress:/)).not.toBeInTheDocument()
  })

  it('does not show a completed setup entry when the key lookup fails', async () => {
    keyLookupError = new Error('Key lookup unavailable')
    await renderOverview()

    expect(
      await screen.findByRole('button', { name: 'Hide setup guide' })
    ).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'Setup guide' })
    ).not.toBeInTheDocument()
  })

  it('opens one-click setup for the preferred enabled key on a later page', async () => {
    const user = userEvent.setup()
    window.localStorage.setItem(storageKey, 'expanded')
    const get = vi.mocked(api.get)
    const overviewResponse = get.getMockImplementation()
    get.mockImplementation(async (url) => {
      if (url === '/api/token/?p=1&size=10') {
        return {
          data: {
            success: true,
            data: {
              total: 11,
              items: Array.from({ length: 10 }, (_, id) => ({
                id: id + 1,
                name: 'Disabled key',
                key: 'masked',
                status: 2,
              })),
            },
          },
        }
      }
      if (url === '/api/token/?p=2&size=10') {
        return {
          data: {
            success: true,
            data: {
              items: [
                { id: 11, name: 'Enabled key', key: 'masked', status: 1 },
              ],
            },
          },
        }
      }
      return overviewResponse?.(url)
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { key: 'fixture-secret' } },
    })

    await renderOverview()
    const setup = await screen.findByRole('button', {
      name: 'One-Click Agent Setup',
    })
    expect(post).not.toHaveBeenCalled()
    await user.click(setup)
    expect(
      await screen.findByRole('dialog', { name: 'One-Click Agent Setup' })
    ).toBeVisible()
    expect(post).toHaveBeenCalledWith('/api/token/11/key')
  })

  it('hides wallet credit and renders active subscription usage in subscription-only mode', async () => {
    const user = userEvent.setup()
    const futureEnd = Math.floor(Date.now() / 1000) + 86400 * 30
    const nextReset = Math.floor(Date.now() / 1000) + 3600 * 6
    const expiredEnd = Math.floor(Date.now() / 1000) - 3600

    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'sub-user',
      role: 1,
      quota: 0,
      used_quota: 0,
      request_count: 0,
    })

    const originalGet = vi.mocked(api.get).getMockImplementation()
    vi.mocked(api.get).mockImplementation(async (url) => {
      if (url === '/api/status') {
        return {
          data: {
            data: {
              api_info_enabled: false,
              announcements_enabled: false,
              faq_enabled: false,
              uptime_kuma_enabled: false,
              SidebarModulesAdmin: JSON.stringify({
                personal: { enabled: true, topup: false },
              }),
            },
          },
        }
      }
      if (url === '/api/subscription/self') {
        const activeSub = {
          subscription: {
            id: 21,
            user_id: 1,
            plan_id: 3,
            status: 'active',
            start_time: futureEnd - 86400 * 60,
            end_time: futureEnd,
            amount_total: 150000000,
            amount_used: 37500000,
            next_reset_time: nextReset,
          },
          plan: {
            id: 3,
            title: 'GPT模型订阅-300额度',
            subtitle: 'OpenAI / GPT 每日 $300 额度',
            quota_reset_period: 'daily',
            sort_order: 10,
          },
        }
        const expiredSub = {
          subscription: {
            id: 19,
            user_id: 1,
            plan_id: 6,
            status: 'expired',
            start_time: expiredEnd - 86400 * 30,
            end_time: expiredEnd,
            amount_total: 2500000,
            amount_used: 500000,
          },
          plan: {
            id: 6,
            title: 'DeepSeek模型订阅-5额度',
            quota_reset_period: 'daily',
            sort_order: 40,
          },
        }
        return {
          data: {
            success: true,
            data: {
              billing_preference: 'subscription_first',
              subscriptions: [activeSub],
              all_subscriptions: [expiredSub, activeSub],
            },
          },
        }
      }
      return originalGet?.(url)
    })

    await renderOverview()

    expect(await screen.findByText('GPT模型订阅-300额度')).toBeVisible()
    expect(screen.getByText('Used 25%')).toBeVisible()
    expect(screen.queryByText('Credit remaining')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('link', { name: 'Wallet' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Add credits')).not.toBeInTheDocument()
    expect(
      screen.queryByText('DeepSeek模型订阅-5额度')
    ).not.toBeInTheDocument()

    await user.click(
      screen.getByRole('button', { name: 'Show inactive (1)' })
    )
    expect(await screen.findByText('DeepSeek模型订阅-5额度')).toBeVisible()
  })
})
