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

import { channelsQueryKeys } from '../../lib/channel-actions'
import type { Channel, ChannelZhipuTelemetry } from '../../types'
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
  configured = false,
  zhipuChannelCount = 0
) {
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/cpr/status') {
      return { data: { success: true, data: { configured } } }
    }
    if (url === '/api/channel/zhipu/status') {
      return {
        data: {
          success: true,
          data: {
            configured: true,
            enabled: true,
            auto_linkage: true,
            interval_seconds: 60,
            channel_count: zhipuChannelCount,
            last_synced_at: 1_800_000_000,
            last_error: '',
          },
        },
      }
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
    .findIndex((header) => header.textContent === 'Subscription Quota')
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

it('shows the quota pause in the row and dialog and filters it separately from exhaustion', async () => {
  localStorage.setItem('channels:view-mode', 'table')
  await renderChannelsPage(async () => {}, [
    {
      ...channel('paused-channel'),
      id: 1,
      cpr_telemetry: {
        status: 'quota_paused',
        weekly_used_percent: 90,
        limit_reached: false,
        requests_1h: 0,
      },
    },
    {
      ...channel('exhausted-channel'),
      id: 2,
      cpr_telemetry: { status: 'quota_exhausted' },
    },
    channel('prod'),
  ])
  const user = userEvent.setup()
  const filter = screen.getByRole('button', { name: 'Quota Paused 1' })
  expect(
    screen.getByRole('button', { name: 'Quota exhausted 1' })
  ).toBeVisible()
  await user.click(filter)
  expect(filter).toHaveAttribute('aria-pressed', 'true')
  expect(screen.queryByText('exhausted-channel')).not.toBeInTheDocument()
  const row = screen.getByRole('row', { name: /paused-channel/ })
  const cell = within(row).getByRole('button', { name: /Quota Paused/ })
  await user.click(cell)
  const dialog = await screen.findByRole('dialog', {
    name: 'CPR account details',
  })
  expect(within(dialog).getByText('Quota Paused')).toBeVisible()
  expect(within(dialog).getByRole('progressbar')).toHaveAttribute(
    'aria-valuenow',
    '90'
  )
})

it('shows the overview and subscription column when CPR is configured without telemetry on the page', async () => {
  localStorage.setItem('channels:view-mode', 'table')
  await renderChannelsPage(async () => {}, [channel('prod')], true)
  expect(screen.getByRole('button', { name: 'Normal 0' })).toBeInTheDocument()
  expect(
    screen.getByRole('columnheader', { name: /^Subscription Quota/ })
  ).toBeVisible()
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

const creditTelemetry: ChannelZhipuTelemetry = {
  plan_level: 'Max',
  quota_mode: 'credit',
  status: 'quota_weekly_exhausted',
  window_5h: { used_percent: 80, used: 80.125, limit: 100, remaining: 19.875 },
  window_weekly: {
    used_percent: 100,
    reset_at: 1_800_000_000,
    reset_at_display: '2027-01-15 08:00:00',
  },
  requests_1h: 10,
  rate_limit_1h: 3,
  rate_limit_rate_1h: 30,
  synced_at: 1_800_000_000,
}

const tokenTelemetry: ChannelZhipuTelemetry = {
  plan_level: 'Lite',
  quota_mode: 'token',
  status: 'normal',
  window_5h: { used_percent: 24 },
  window_monthly: {
    used_percent: 20,
    used: 4,
    limit: 20,
    remaining: 16,
    usage_details: [
      { model_code: 'search-prime', usage: 2 },
      { model_code: 'web-reader', usage: 1 },
      { model_code: 'zread', usage: 1 },
    ],
  },
  requests_1h: 0,
  rate_limit_1h: 0,
  synced_at: 1_800_000_000,
}

it('shares the subscription quota column across CPR and both Zhipu quota modes', async () => {
  localStorage.setItem('channels:view-mode', 'table')
  await renderChannelsPage(async () => {}, [
    {
      ...channel('prod'),
      cpr_telemetry: { status: 'normal', weekly_used_percent: 43 },
    },
    {
      ...channel('credit channel'),
      id: 4,
      type: 26,
      zhipu_telemetry: creditTelemetry,
    },
    {
      ...channel('token channel'),
      id: 5,
      type: 26,
      zhipu_telemetry: tokenTelemetry,
    },
  ])
  const quotaIndex = screen
    .getAllByRole('columnheader')
    .findIndex((header) => header.textContent === 'Subscription Quota')
  expect(quotaIndex).toBeGreaterThanOrEqual(0)
  function quotaCell(name: string) {
    const row = screen.getByRole('row', { name: new RegExp(name) })
    return within(within(row).getAllByRole('cell')[quotaIndex])
  }

  expect(quotaCell('prod').getByRole('button')).toHaveTextContent('Weekly 43%')
  const credit = quotaCell('credit channel')
  expect(credit.getByRole('button')).toHaveTextContent(
    /Weekly Exhausted.*GLM Max.*Credit/
  )
  expect(credit.getByText('5h 80%')).toHaveClass('text-warning')
  expect(credit.getByText('Weekly 100%')).toHaveClass('text-destructive')
  expect(credit.getByText('Rate limit 30% (10)')).toHaveClass('text-warning')
  expect(credit.getByTitle('2027-01-15 08:00:00')).toHaveTextContent(
    /\d\d-\d\d \d\d:\d\d/
  )
  const token = quotaCell('token channel').getByRole('button')
  expect(token).toHaveTextContent(
    /Normal.*GLM Lite.*Token.*5h 24%.*No requests in 1h/
  )
  expect(token).not.toHaveTextContent('Weekly')
  await userEvent.setup().click(token)
  const dialog = within(
    screen.getByRole('dialog', { name: 'Zhipu Coding Plan details' })
  )
  expect(
    dialog.getByRole('heading', { name: 'Monthly MCP / Tools' })
  ).toBeVisible()
  expect(dialog.getByText('4 / 20 (20%)')).toBeVisible()
  for (const tool of ['search-prime', 'web-reader', 'zread']) {
    expect(dialog.getByText(tool)).toBeVisible()
  }
  expect(
    dialog.queryByRole('heading', { name: 'Weekly Window' })
  ).not.toBeInTheDocument()
})

it.each(['glm-coding-plan', 'glm-coding-plan-international'])(
  'shows an empty subscription quota cell and enables Zhipu sync before telemetry for %s',
  async (base_url) => {
    localStorage.setItem('channels:view-mode', 'table')
    await renderChannelsPage(async () => {}, [
      { ...channel('prod'), type: 26, base_url },
    ])
    const headers = screen.getAllByRole('columnheader')
    const header = screen.getByRole('columnheader', {
      name: /^Subscription Quota/,
    })
    const cells = within(
      screen.getByRole('row', { name: /prod/ })
    ).getAllByRole('cell')
    expect(cells[headers.indexOf(header)]).toHaveTextContent(/^-$/)
    expect(screen.getByRole('button', { name: 'Healthy 0' })).toBeVisible()
  }
)

it('honors saved cpr column visibility when Zhipu accounts are present', async () => {
  localStorage.setItem('channels:view-mode', 'table')
  localStorage.setItem(
    'channels:column-visibility',
    JSON.stringify({ cpr: false })
  )
  await renderChannelsPage(async () => {}, [
    { ...channel('prod'), zhipu_telemetry: tokenTelemetry },
  ])
  expect(screen.getByRole('button', { name: 'Healthy 1' })).toBeVisible()
  expect(
    screen.queryByRole('columnheader', { name: /^Subscription Quota/ })
  ).not.toBeInTheDocument()
})

it('offers the same Zhipu dialog from a channel card', async () => {
  await renderChannelsPage(async () => {}, [
    { ...channel('prod'), zhipu_telemetry: tokenTelemetry },
  ])
  await userEvent
    .setup()
    .click(screen.getByRole('button', { name: /GLM Lite/ }))
  expect(
    screen.getByRole('dialog', { name: 'Zhipu Coding Plan details' })
  ).toBeVisible()
})

it('shows Zhipu status and switches between page-scoped subscription filters', async () => {
  localStorage.setItem('channels:view-mode', 'table')
  const get = await renderChannelsPage(
    async () => {},
    [
      { ...channel('prod'), cpr_telemetry: { status: 'normal' } },
      { ...channel('credit channel'), id: 4, zhipu_telemetry: creditTelemetry },
      { ...channel('token channel'), id: 5, zhipu_telemetry: tokenTelemetry },
      {
        ...channel('failed channel'),
        id: 6,
        zhipu_telemetry: { ...tokenTelemetry, status: 'auth_error' },
      },
    ],
    false,
    4
  )
  expect(screen.getByText('Auto-linkage on')).toBeVisible()
  expect(screen.getByText(/^Last synced · /)).toBeVisible()
  expect(screen.getByRole('button', { name: 'Healthy 1' })).toBeVisible()
  const user = userEvent.setup()
  const cpr = screen.getByRole('button', { name: 'Normal 1' })
  await user.click(cpr)
  expect(screen.queryByText('credit channel')).not.toBeInTheDocument()

  const exhausted = screen.getByRole('button', { name: 'Exhausted 1' })
  await user.click(exhausted)
  expect(exhausted).toHaveAttribute('aria-pressed', 'true')
  expect(cpr).toHaveAttribute('aria-pressed', 'false')
  expect(screen.getByText('credit channel')).toBeVisible()
  expect(screen.queryByText('prod')).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Error 1' }))
  expect(screen.getByText('failed channel')).toBeVisible()
  expect(
    get.mock.calls.filter(([url]) => url === '/api/channel/search')
  ).toHaveLength(1)
})

it.each(['successful', 'failed'] as const)(
  'refreshes Zhipu list, detail, and status after a %s single-channel sync',
  async (outcome) => {
    useAuthStore.setState({
      auth: {
        ...originalAuth,
        user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
      },
    })
    const get = await renderChannelsPage(async () => {}, [
      {
        ...channel('prod'),
        zhipu_telemetry: {
          ...creditTelemetry,
          sync_error: 'Upstream timed out',
        },
      },
    ])
    const detailKey = channelsQueryKeys.detail(3)
    const client = clients.at(-1)
    if (!client) throw new Error('Channels query client was not created')
    client.setQueryData(detailKey, channel('prod'))
    const post = vi.spyOn(api, 'post')
    if (outcome === 'failed') {
      post.mockResolvedValue({
        data: { success: false, message: 'Sync failed' },
      })
    } else {
      post.mockResolvedValue({
        data: {
          success: true,
          data: {
            channel_id: 3,
            status: 1,
            zhipu_telemetry: creditTelemetry,
            balance_detail: null,
          },
        },
      })
    }

    const user = userEvent.setup()
    const trigger = screen.getByRole('button', { name: /GLM Max/ })
    trigger.focus()
    await user.keyboard('{Enter}')
    const dialog = within(
      screen.getByRole('dialog', { name: 'Zhipu Coding Plan details' })
    )
    expect(dialog.getByText('80.125 / 100 (80%)')).toBeVisible()
    expect(dialog.getByText('Remaining · 19.875')).toBeVisible()
    expect(dialog.getByText('Reset time · 2027-01-15 08:00:00')).toBeVisible()
    expect(dialog.getByText('3 / 10 (30%)')).toBeVisible()
    expect(dialog.getByRole('alert')).toHaveTextContent('Upstream timed out')
    await user.click(dialog.getByRole('button', { name: 'Sync now' }))
    expect(post).toHaveBeenCalledWith('/api/channel/3/zhipu/sync')
    await waitFor(() => {
      expect(dialog.getByRole('button', { name: 'Sync now' })).toBeEnabled()
      expect(client.getQueryState(detailKey)?.isInvalidated).toBe(true)
      for (const path of ['/api/channel/search', '/api/channel/zhipu/status']) {
        expect(get.mock.calls.filter(([url]) => url === path)).toHaveLength(2)
      }
    })
    await user.keyboard('{Escape}')
    expect(trigger).toHaveFocus()
  }
)

it.each(['partial', 'failed'] as const)(
  'refreshes all channel queries after a %s bulk Zhipu sync',
  async (outcome) => {
    useAuthStore.setState({
      auth: {
        ...originalAuth,
        user: { id: 1, username: 'root', role: ROLE.SUPER_ADMIN },
      },
    })
    const get = await renderChannelsPage(
      async () => {},
      [channel('prod')],
      false,
      2
    )
    const warning = vi.spyOn(toast, 'warning')
    const success = vi.spyOn(toast, 'success')
    const post = vi.spyOn(api, 'post')
    if (outcome === 'partial') {
      post.mockResolvedValue({
        status: 200,
        data: {
          success: true,
          data: {
            enabled: true,
            synced: 1,
            auto_disabled: 0,
            auto_enabled: 1,
            unmatched: 0,
            synced_at: 1_800_000_000,
            errors: ['Upstream timed out'],
          },
        },
      })
    } else {
      post.mockRejectedValue(new Error('Zhipu sync failed'))
    }

    await userEvent
      .setup()
      .click(await screen.findByRole('button', { name: 'Sync Zhipu Now' }))
    expect(post).toHaveBeenCalledWith('/api/channel/zhipu/sync')
    await waitFor(() => {
      for (const path of [
        '/api/channel/search',
        '/api/channel/zhipu/status',
        '/api/channel/cpr/status',
      ]) {
        expect(get.mock.calls.filter(([url]) => url === path)).toHaveLength(2)
      }
    })
    if (outcome === 'partial') {
      expect(warning).toHaveBeenCalledWith(
        'Synced 1 · Auto-disabled 0 · Auto-enabled 1',
        { description: 'Sync error' }
      )
    } else {
      expect(warning).not.toHaveBeenCalled()
    }
    expect(success).not.toHaveBeenCalled()
  }
)

it.each(['channel', 'response'] as const)(
  'refreshes the list and Zhipu status after balance lookup when the %s has telemetry',
  async (source) => {
    localStorage.setItem('channels:view-mode', 'table')
    const get = await renderChannelsPage(async () => {}, [
      {
        ...channel('prod'),
        type: 26,
        balance_detail: { windows: [{ name: '5h', used: 80, limit: 100 }] },
        zhipu_telemetry: source === 'channel' ? creditTelemetry : undefined,
      },
    ])
    get.mockResolvedValueOnce({
      data: {
        success: true,
        balance: 0,
        zhipu_telemetry: source === 'response' ? creditTelemetry : undefined,
      },
    })
    await userEvent
      .setup()
      .click(
        within(screen.getByRole('row', { name: /prod/ })).getByText('80% used')
      )
    expect(get).toHaveBeenCalledWith(
      '/api/channel/update_balance/3',
      expect.anything()
    )
    await waitFor(() => {
      for (const path of ['/api/channel/search', '/api/channel/zhipu/status']) {
        expect(get.mock.calls.filter(([url]) => url === path)).toHaveLength(2)
      }
    })
  }
)

it.each([
  {
    provider: 'Zhipu',
    outcome: 'rejected',
    channelFields: { type: 26, base_url: 'glm-coding-plan' },
    statusPath: '/api/channel/zhipu/status',
  },
  {
    provider: 'CPR',
    outcome: 'unsuccessful',
    channelFields: { cpr_telemetry: { status: 'normal' } },
    statusPath: '/api/channel/cpr/status',
  },
])(
  'refreshes the list, detail, and $provider status after a $outcome balance lookup',
  async ({ outcome, channelFields, statusPath }) => {
    localStorage.setItem('channels:view-mode', 'table')
    const rowChannel = {
      ...channel('prod'),
      ...channelFields,
      balance_detail: { windows: [{ name: '5h', used: 80, limit: 100 }] },
    }
    const get = await renderChannelsPage(async () => {}, [rowChannel])
    const client = clients.at(-1)
    if (!client) throw new Error('Channels query client was not created')
    const detailKey = channelsQueryKeys.detail(rowChannel.id)
    client.setQueryData(detailKey, rowChannel)

    if (outcome === 'rejected') {
      get.mockRejectedValueOnce(new Error('Balance update failed'))
    } else {
      get.mockResolvedValueOnce({
        data: { success: false, message: 'Balance update failed' },
      })
    }
    await userEvent
      .setup()
      .click(
        within(screen.getByRole('row', { name: /prod/ })).getByText('80% used')
      )
    expect(get).toHaveBeenCalledWith(
      '/api/channel/update_balance/3',
      expect.anything()
    )
    await waitFor(() => {
      for (const path of ['/api/channel/search', statusPath]) {
        expect(get.mock.calls.filter(([url]) => url === path)).toHaveLength(2)
      }
      expect(client.getQueryState(detailKey)?.isInvalidated).toBe(true)
    })
  }
)
