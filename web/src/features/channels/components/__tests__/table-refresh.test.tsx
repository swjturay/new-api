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
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { toast } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { Channel } from '../../types'
import { ChannelsProvider } from '../channels-provider'
import { ChannelsTable } from '../channels-table'

const i18n = createInstance()
await i18n.init({
  lng: 'en',
  resources: { en: { translation: {} } },
  initAsync: false,
})
const originalAuth = useAuthStore.getState().auth
const clients: QueryClient[] = []

function channel(name: string): Channel {
  return {
    id: 3,
    type: 1,
    key: '',
    status: 1,
    name,
    created_time: 0,
    test_time: 0,
    response_time: 0,
    other: '',
    balance: 0,
    balance_updated_time: 0,
    models: 'gpt-4o',
    group: 'vip',
    used_quota: 0,
    other_info: '',
    remark: '',
    max_input_tokens: 0,
    channel_info: {
      is_multi_key: false,
      multi_key_size: 0,
      multi_key_polling_index: 0,
      multi_key_mode: 'random',
    },
    settings: '{}',
  }
}

beforeEach(() => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  localStorage.clear()
})

afterEach(() => {
  cleanup()
  useAuthStore.setState({ auth: originalAuth })
  localStorage.clear()
  clients.splice(0).forEach((client) => client.clear())
  vi.restoreAllMocks()
})

async function renderChannelsPage(
  searchGate: () => Promise<void>,
  items = [channel('prod')],
  configured = false
) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/cpr/status') {
      return { data: { success: true, data: { configured } } }
    }
    if (url === '/api/channel/search') {
      await searchGate()
      return {
        data: {
          success: true,
          data: {
            items: structuredClone(items),
            total: items.length,
            type_counts: {},
          },
        },
      }
    }
    return { data: { success: true, data: ['vip'] } }
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  clients.push(client)
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const channelsRoute = createRoute({
    getParentRoute: () => auth,
    path: 'channels/',
    component: () => (
      <ChannelsProvider>
        <ChannelsTable />
      </ChannelsProvider>
    ),
  })
  const initialEntry =
    '/channels/?filter=prod&group=%5B%22vip%22%5D&status=%5B%22enabled%22%5D&model=gpt-4o'
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([channelsRoute])]),
    history: createMemoryHistory({ initialEntries: [initialEntry] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )
  expect((await screen.findAllByText('prod')).length).toBeGreaterThan(0)
  return get
}

it('refetches the channel list with the current filters and marks Refresh busy while it runs', async () => {
  let gate = Promise.resolve()
  const get = await renderChannelsPage(() => gate)
  const searchCalls = () =>
    get.mock.calls.filter(([url]) => url === '/api/channel/search')
  expect(screen.queryByText('CPR on this page')).not.toBeInTheDocument()
  const refresh = screen.getByRole('button', { name: 'Refresh' })
  expect(searchCalls()).toHaveLength(1)
  expect(refresh).toHaveAttribute('aria-busy', 'false')

  let release!: () => void
  gate = new Promise((resolve) => {
    release = resolve
  })
  refresh.focus()
  await userEvent.setup().keyboard('{Enter}')

  await waitFor(() => expect(searchCalls()).toHaveLength(2))
  expect(searchCalls()[1][1]?.params).toEqual(searchCalls()[0][1]?.params)
  expect(refresh).toHaveAttribute('aria-busy', 'true')
  release()
  await waitFor(() => expect(refresh).toHaveAttribute('aria-busy', 'false'))
})

it('renders CPR rows, scopes pills to the loaded page, and refreshes telemetry after syncing', async () => {
  localStorage.setItem('channels:view-mode', 'table')
  useAuthStore.setState({
    auth: {
      ...originalAuth,
      user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  const statuses = [
    'normal',
    'quota_exhausted',
    'error',
    'protected',
    'disabled',
  ]
  const labels = [
    'Normal',
    'Quota exhausted',
    'Credential error',
    'Partially protected',
    'Account disabled',
  ]
  const channels = statuses.map((status, i) => ({
    ...channel(`account-${i}`),
    id: i + 10,
    cpr_telemetry: {
      status,
      plan_type_display: 'Pro',
      proxy_name: 'DE01',
      account_email: 'private@example.org',
      weekly_used_percent: [43, 100, 80, 21, 0][i],
      limit_reached: i === 3,
      weekly_reset_at: 1_800_000_000,
      weekly_reset_at_display: '2027-01-15 08:00:00 UTC',
      requests_1h: i === 4 ? 0 : 240,
      overload_rate_1h: [0.4, 48, 10, 30, null][i],
    },
  }))
  const get = await renderChannelsPage(async () => {}, [
    ...channels,
    channel('prod'),
  ])
  const searches = () =>
    get.mock.calls.filter(([url]) => url === '/api/channel/search').length
  const rowFor = (name: string) =>
    within(screen.getByRole('row', { name: new RegExp(name) }))
  for (const [i, label] of labels.entries()) {
    const row = rowFor(`account-${i}`)
    const trigger = row.getByRole('button', { name: /Pro · DE01/ })
    expect(trigger).toHaveTextContent(label)
    const quota = within(trigger).getByText(
      `Weekly ${channels[i].cpr_telemetry.weekly_used_percent}%`
    )
    expect(quota).toHaveClass(
      [
        'text-muted-foreground',
        'text-destructive',
        'text-warning',
        'text-destructive',
        'text-muted-foreground',
      ][i]
    )
    if (i < 4) {
      expect(within(trigger).getByText(/^Overload/)).toHaveClass(
        ['text-success', 'text-destructive', 'text-warning', 'text-warning'][i]
      )
    }
    expect(
      within(trigger).getByTitle('2027-01-15 08:00:00 UTC')
    ).toHaveTextContent(/\d\d-\d\d \d\d:\d\d/)
    expect(trigger).toHaveTextContent(
      i === 4
        ? 'No requests in 1h'
        : `Overload ${channels[i].cpr_telemetry.overload_rate_1h}% (240)`
    )
  }
  const cprIndex = screen
    .getAllByRole('columnheader')
    .findIndex((header) => header.textContent === 'CPR Status')
  expect(rowFor('prod').getAllByRole('cell')[cprIndex]).toHaveTextContent(/^-$/)
  const user = userEvent.setup()
  for (const label of labels.slice(0, 3)) {
    expect(
      screen.getByRole('button', { name: `${label} 1` })
    ).toBeInTheDocument()
  }
  const overload = screen.getByRole('button', {
    name: 'High overload (>30%) 1',
  })
  await user.click(overload)
  expect(screen.getByText('account-1')).toBeInTheDocument()
  expect(screen.queryByText('prod')).not.toBeInTheDocument()
  await user.click(overload)
  expect(searches()).toBe(1)
  const success = vi.spyOn(toast, 'success')
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/channel/10/cpr/sync') {
      channels[0].cpr_telemetry = {
        ...channels[0].cpr_telemetry,
        weekly_used_percent: 57,
      }
      return {
        data: {
          success: true,
          data: {
            channel_id: 10,
            status: 1,
            cpr_telemetry: channels[0].cpr_telemetry,
          },
        },
      }
    }
    return {
      data: {
        success: true,
        data: { synced: 5, auto_disabled: 2, auto_enabled: 1 },
      },
    }
  })
  await user.click(
    rowFor('account-0').getByRole('button', { name: /Pro · DE01/ })
  )
  const dialog = within(
    await screen.findByRole('dialog', { name: 'CPR account details' })
  )
  expect(dialog.getByText('private@example.org')).toBeInTheDocument()
  await user.click(dialog.getByRole('button', { name: 'Sync CPR now' }))
  await waitFor(() => expect(searches()).toBe(2))
  await waitFor(() =>
    expect(dialog.getByRole('progressbar')).toHaveAttribute(
      'aria-valuenow',
      '57'
    )
  )
  expect(post.mock.calls[0][0]).toBe('/api/channel/10/cpr/sync')
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Hide' }))
  await user.click(screen.getAllByRole('button', { name: /Weekly 57%/ })[0])
  expect(
    await screen.findByRole('dialog', { name: 'CPR account details' })
  ).toBeInTheDocument()
  expect(screen.queryByText('private@example.org')).not.toBeInTheDocument()
  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: 'Sync CPR status' }))
  await waitFor(() => expect(searches()).toBe(3))
  expect(post.mock.calls[1][0]).toBe('/api/channel/cpr/sync')
  expect(success).toHaveBeenCalledWith(
    'Synced 5 · Auto-disabled 2 · Auto-enabled 1'
  )
})

it('shows the overview for a configured deployment even on a page without CPR channels', async () => {
  await renderChannelsPage(async () => {}, [channel('prod')], true)
  expect(screen.getByRole('button', { name: 'Normal 0' })).toBeInTheDocument()
  expect(screen.queryByText('CPR Status')).not.toBeInTheDocument()
})

it.each(['partial bulk', 'rejected bulk', 'rejected single'] as const)(
  'refetches the channel list and CPR status after a %s sync',
  async (outcome) => {
    localStorage.setItem('channels:view-mode', 'table')
    useAuthStore.setState({
      auth: {
        ...originalAuth,
        user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
      },
    })
    const get = await renderChannelsPage(async () => {}, [
      {
        ...channel('prod'),
        cpr_telemetry: { status: 'normal', weekly_used_percent: 43 },
      },
    ])
    const warning = vi.spyOn(toast, 'warning')
    const success = vi.spyOn(toast, 'success')
    const post = vi.spyOn(api, 'post')
    if (outcome === 'partial bulk') {
      post.mockResolvedValue({
        status: 200,
        data: {
          success: true,
          data: {
            synced: 2,
            auto_disabled: 1,
            auto_enabled: 0,
            errors: ['Failed to store telemetry for channel 4'],
          },
        },
      })
    } else {
      post.mockRejectedValue(new Error('CPR sync failed'))
    }

    const user = userEvent.setup()
    if (outcome === 'rejected single') {
      await user.click(screen.getByRole('button', { name: /Weekly 43%/ }))
      await user.click(screen.getByRole('button', { name: 'Sync CPR now' }))
      expect(post).toHaveBeenCalledWith('/api/channel/3/cpr/sync')
    } else {
      await user.click(screen.getByRole('button', { name: 'Sync CPR status' }))
      expect(post).toHaveBeenCalledWith('/api/channel/cpr/sync')
    }

    await waitFor(() => {
      for (const path of ['/api/channel/search', '/api/channel/cpr/status']) {
        expect(get.mock.calls.filter(([url]) => url === path)).toHaveLength(2)
      }
    })
    if (outcome === 'partial bulk') {
      expect(warning).toHaveBeenCalledWith(
        'Synced 2 · Auto-disabled 1 · Auto-enabled 0',
        { description: 'Sync error' }
      )
    } else {
      expect(warning).not.toHaveBeenCalled()
    }
    expect(success).not.toHaveBeenCalled()
  }
)

it.each(['channel', 'response'] as const)(
  'clicking the balance badge refetches the list and CPR status when the %s has telemetry',
  async (source) => {
    localStorage.setItem('channels:view-mode', 'table')
    const telemetry = { status: 'normal' }
    const get = await renderChannelsPage(async () => {}, [
      {
        ...channel('prod'),
        balance_detail: { windows: [{ name: 'Weekly', used: 43, limit: 100 }] },
        cpr_telemetry: source === 'channel' ? telemetry : undefined,
      },
    ])
    get.mockResolvedValueOnce({
      data: {
        success: true,
        balance: 0,
        cpr_telemetry: source === 'response' ? telemetry : undefined,
      },
    })

    const row = within(screen.getByRole('row', { name: /prod/ }))
    await userEvent.setup().click(row.getByText('43% used'))

    expect(get).toHaveBeenCalledWith(
      '/api/channel/update_balance/3',
      expect.anything()
    )
    await waitFor(() => {
      for (const path of ['/api/channel/search', '/api/channel/cpr/status']) {
        expect(get.mock.calls.filter(([url]) => url === path)).toHaveLength(2)
      }
    })
  }
)
