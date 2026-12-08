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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ISpec } from '@visactor/vchart'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as CostsRoute } from '@/routes/insights/costs'
import { Route as InsightsRoute } from '@/routes/insights/route'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { INSIGHTS_QUERY_KEY } from '../api'
import type { CostAccountItem, CostDashboard } from '../costs/types'
import type { InsightsBootstrap } from '../types'

vi.mock('../components/insights-chart', () => ({
  default: ({ spec }: { spec: ISpec }) => {
    const data = Array.isArray(spec.data) ? spec.data[0] : undefined
    const values = data && 'values' in data ? data.values : undefined
    return <div data-testid='cost-trend-data'>{JSON.stringify(values)}</div>
  },
}))

const viewer = {
  id: 4,
  username: 'analyst',
  role: ROLE.USER,
  insights_access: true,
}
const admin = { ...viewer, role: ROLE.ADMIN, insights_access: false }
const bootstrap: InsightsBootstrap = {
  timezone: 'Asia/Shanghai',
  generated_at: '2026-10-15T00:00:00+08:00',
  today: '2026-10-15',
  can_view_insights: true,
  is_admin: false,
  departments: [],
  models: [],
  coverage: {
    start_date: '2026-06-01',
    end_date: '2026-10-15',
    has_sub2api_archive: false,
  },
}
const contributor = {
  id: 9,
  name: 'Jane',
  department_id: 'research',
  department: 'Research',
  status: 1,
}
const missing: CostAccountItem = {
  account_key: 'channel:11',
  channel_id: 11,
  name: 'Shared Pro',
  platform: 'OpenAI',
  auth_type: 'cpr',
  status: 'active',
  is_archived: false,
  deleted_month: '',
  registered: true,
  inherited: true,
  configuration_month: '2026-09',
  contributor,
  payment_method: 'subscription',
  request_count: 35,
  tokens: 4200,
  platform_cost: '30.00',
  actual_cost: null,
  savings: null,
  previous_actual_cost: '12.34',
  previous_actual_cost_month: '2026-09',
  notes: '',
  updated_at: null,
  cpr_telemetry: {
    plan_type_display: 'ProLite',
    weekly_used_percent: 42.5,
    status: 'normal',
    proxy_name: 'Proxy A',
  },
}
const confirmedZero: CostAccountItem = {
  ...missing,
  account_key: 'sub2api:24',
  channel_id: null,
  name: 'Archived Zero',
  is_archived: true,
  deleted_month: '2026-09',
  actual_cost: '0.00',
  savings: '30.00',
  cpr_telemetry: null,
}
const unregistered: CostAccountItem = {
  ...missing,
  account_key: 'channel:5',
  channel_id: 5,
  name: 'New account',
  registered: false,
  inherited: false,
  configuration_month: undefined,
  contributor: null,
  payment_method: '',
  previous_actual_cost: null,
  cpr_telemetry: null,
}
const summary = {
  contributor_count: 1,
  account_count: 2,
  platform_cost: '60.00',
  actual_cost: '0.00',
  savings: '30.00',
  completed_accounts: 1,
  total_accounts: 2,
}
const dashboard: CostDashboard = {
  month: bootstrap.today.slice(0, 7),
  in_progress: true,
  summary,
  trend: [{ ...summary, month: '2026-10' }],
  contribution_departments: [
    {
      ...summary,
      id: 'research',
      name: 'Research',
      request_count: 35,
      tokens: 4200,
    },
  ],
  usage_departments: [
    {
      id: 'design',
      name: 'Design',
      request_count: 35,
      tokens: 4200,
      platform_cost: '60.00',
    },
  ],
  flows: [
    {
      contribution_department_id: 'research',
      contribution_department: 'Research',
      usage_department_id: 'design',
      usage_department: 'Design',
      platform_cost: '59.95',
    },
  ],
  accounts: {
    items: [missing, confirmedZero, unregistered],
    total: 21,
    page: 1,
    page_size: 20,
    pages: 2,
  },
  dimensions: {
    contributors: [contributor],
    departments: [{ value: 'research', label: 'Research' }],
    platforms: ['OpenAI'],
    statuses: ['active', 'archived', 'disabled'],
    payment_methods: [
      { value: 'subscription', label: '订阅' },
      { value: 'payg', label: '即用即付' },
    ],
  },
}

const clients: QueryClient[] = []
afterEach(() => {
  cleanup()
  for (const client of clients.splice(0)) client.clear()
  useAuthStore.getState().auth.reset()
})

async function setup(actor: AuthUser = viewer, language = 'en') {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  useAuthStore.getState().auth.setUser(actor)
  const success = (data: unknown) => ({
    data: { success: true, message: '', data },
  })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/user/self') return success(actor)
    if (url === '/api/insights/bootstrap') return success(bootstrap)
    if (
      url === '/api/insights/costs' &&
      config?.params instanceof URLSearchParams
    ) {
      const page = Number(config.params.get('page'))
      const pageSize = Number(config.params.get('page_size'))
      return success({
        ...dashboard,
        month: config.params.get('month'),
        in_progress: config.params.get('month') === dashboard.month,
        accounts: {
          ...dashboard.accounts,
          page,
          page_size: pageSize,
          pages: Math.ceil(dashboard.accounts.total / pageSize),
        },
      })
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  const put = vi.spyOn(api, 'put').mockResolvedValue(success(null))
  const post = vi.spyOn(api, 'post').mockResolvedValue(success(null))
  const client = new QueryClient()
  clients.push(client)
  const i18n = createInstance()
  await i18n.init({ lng: language, fallbackLng: 'en', resources: { zh } })
  const root = createRootRoute()
  const layout = createRoute({
    getParentRoute: () => root,
    path: 'insights',
    component: InsightsRoute.options.component,
  })
  const costs = createRoute({
    getParentRoute: () => layout,
    path: 'costs',
    component: CostsRoute.options.component,
  })
  const router = createRouter({
    routeTree: root.addChildren([layout.addChildren([costs])]),
    history: createMemoryHistory({ initialEntries: ['/insights/costs'] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )

  return {
    user: userEvent.setup(),
    client,
    put,
    post,
    requests: () =>
      get.mock.calls
        .filter(([url]) => url === '/api/insights/costs')
        .flatMap(([, config]) =>
          config?.params instanceof URLSearchParams
            ? [Object.fromEntries(config.params)]
            : []
        ),
  }
}

describe('cost route access', () => {
  it('shows the overview, trend, department data, accounts and CPR telemetry to an Insights viewer', async () => {
    const session = await setup()
    expect(
      await screen.findByRole('region', { name: 'Monthly cost overview' })
    ).toHaveTextContent('50%')
    expect(
      screen.getByRole('link', { name: 'Cost Data', current: 'page' })
    ).toHaveAttribute('href', '/insights/costs')
    expect(screen.getByText('This month is in progress')).toBeVisible()
    expect(
      screen.getByRole('img', { name: '12-month cost trend' })
    ).toBeVisible()
    expect(await screen.findByTestId('cost-trend-data')).toHaveTextContent(
      '"completeness":"1 / 2"'
    )
    expect(
      screen.getByRole('table', { name: 'Contribution departments' })
    ).toHaveTextContent('Research')
    expect(
      screen.getByRole('table', { name: 'Usage departments' })
    ).toHaveTextContent('Design')
    expect(
      screen.getByRole('table', { name: 'Department cost flow' })
    ).toHaveTextContent('$59.95')
    const accounts = within(
      screen.getByRole('region', { name: 'Monthly accounts' })
    )
    expect(accounts.getByText('CPR ProLite')).toBeVisible()
    expect(accounts.getByText('Weekly 42.5%')).toBeVisible()
    expect(accounts.getByText('Normal')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: /edit|register|stop/i })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(session.requests()).toEqual([
      { month: '2026-10', page: '1', page_size: '20' },
    ])
  })

  it('shows Forbidden without requesting costs for an unauthorized user', async () => {
    const session = await setup({ ...viewer, insights_access: false })
    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(session.requests()).toHaveLength(0)
    expect(screen.queryByText('Shared Pro')).not.toBeInTheDocument()
  })

  it('distinguishes unentered cost from confirmed zero and marks deleted accounts in Chinese', async () => {
    await setup(viewer, 'zh')
    const missingRow = within(
      await screen.findByRole('row', { name: /Shared Pro/ })
    )
    const zeroRow = within(screen.getByRole('row', { name: /Archived Zero/ }))
    expect(missingRow.getByText('未录入')).toBeVisible()
    expect(zeroRow.getByText('$0.00')).toBeVisible()
    expect(zeroRow.getByText('已归档')).toBeVisible()
    expect(zeroRow.getByText('已于 2026-09 删除')).toBeVisible()
  })
})

describe('account filters and pagination', () => {
  it('honors month bounds and returns to page one after page-size and search changes', async () => {
    const session = await setup()
    await screen.findByText('Shared Pro')
    const monthTrigger = screen.getByRole('button', { name: 'Cost month' })
    await session.user.click(monthTrigger)
    expect(screen.getByRole('button', { name: 'May 2026' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Nov 2026' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Jun 2026' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Oct 2026' })).toBeEnabled()
    await session.user.click(monthTrigger)
    await session.user.click(
      screen.getByRole('button', { name: 'Go to next page' })
    )
    await screen.findByText('2 / 2')
    expect(session.requests().at(-1)).toMatchObject({ page: '2' })
    await session.user.click(
      screen.getByRole('combobox', { name: 'Rows per page' })
    )
    await session.user.click(await screen.findByRole('option', { name: '50' }))
    await waitFor(() =>
      expect(session.requests().at(-1)).toMatchObject({
        page: '1',
        page_size: '50',
      })
    )
    await session.user.type(
      screen.getByRole('searchbox', { name: 'Account name or key' }),
      'Shared'
    )
    await session.user.type(
      screen.getByRole('searchbox', { name: 'Contributor' }),
      'Jane'
    )
    await waitFor(() =>
      expect(session.requests().at(-1)).toMatchObject({
        q: 'Shared',
        contributor: 'Jane',
      })
    )
    for (const [label, option, filter] of [
      ['Contribution department', 'Research', { department: 'research' }],
      ['Platform', 'OpenAI', { platform: 'OpenAI' }],
      ['Payment method', 'Pay as you go', { payment_method: 'payg' }],
      ['Account status', 'Disabled', { status: 'disabled' }],
      ['Cost entry completeness', 'Entered', { completeness: 'completed' }],
      ['Registration status', 'Unregistered', { registration: 'unregistered' }],
    ] as const) {
      await session.user.click(screen.getByRole('combobox', { name: label }))
      await session.user.click(
        await screen.findByRole('option', { name: option })
      )
      await waitFor(() =>
        expect(session.requests().at(-1)).toMatchObject(filter)
      )
    }
    await session.user.click(monthTrigger)
    await session.user.click(
      await screen.findByRole('button', { name: 'Sep 2026' })
    )
    await waitFor(() =>
      expect(session.requests().at(-1)).toMatchObject({
        month: '2026-09',
        page: '1',
      })
    )
    expect(
      screen.queryByText('This month is in progress')
    ).not.toBeInTheDocument()
  })
})

describe('admin cost records', () => {
  it('fills the previous month’s amount without saving and validates decimal precision before PUT', async () => {
    const session = await setup(admin, 'zh')
    const departmentKey = [...INSIGHTS_QUERY_KEY, 'department-details-test']
    session.client.setQueryData(departmentKey, { placeholder: true })
    const row = within(await screen.findByRole('row', { name: /Shared Pro/ }))
    await session.user.click(row.getByRole('button', { name: '编辑' }))
    const dialog = within(await screen.findByRole('dialog'))
    const amount = dialog.getByLabelText('真实支出（USD）')
    await session.user.click(
      dialog.getByRole('button', { name: '填入上月参考值（$12.34）' })
    )
    expect(amount).toHaveValue('12.34')
    expect(dialog.getByText('$17.66')).toBeVisible()
    expect(session.put).not.toHaveBeenCalled()

    for (const invalid of ['1.234', '-1']) {
      fireEvent.change(amount, { target: { value: invalid } })
      await session.user.click(dialog.getByRole('button', { name: '保存' }))
      expect(await dialog.findByRole('alert')).toHaveTextContent(
        '最多保留两位小数'
      )
      expect(session.put).not.toHaveBeenCalled()
    }
    await session.user.click(
      dialog.getByRole('button', { name: '填入上月参考值（$12.34）' })
    )
    await session.user.click(dialog.getByRole('button', { name: '保存' }))
    await waitFor(() =>
      expect(session.put).toHaveBeenCalledExactlyOnceWith(
        '/api/insights/admin/costs/accounts/channel%3A11/months/2026-10',
        {
          contributor_user_id: 9,
          payment_method: 'subscription',
          actual_cost: '12.34',
          notes: '',
        }
      )
    )
    await waitFor(() => expect(session.requests()).toHaveLength(2))
    expect(session.client.getQueryState(departmentKey)?.isInvalidated).toBe(
      true
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('requires a contributor and registers with a null amount when the input is blank', async () => {
    const session = await setup(admin)
    await session.user.click(
      await screen.findByRole('button', { name: 'Register account' })
    )
    const dialog = within(await screen.findByRole('dialog'))
    expect(
      dialog.queryByRole('button', { name: /use previous month/i })
    ).not.toBeInTheDocument()
    await session.user.click(dialog.getByRole('button', { name: 'Save' }))
    expect(await dialog.findByRole('alert')).toHaveTextContent(
      'Select a contributor.'
    )
    expect(session.put).not.toHaveBeenCalled()
    await session.user.type(
      dialog.getByRole('combobox', { name: 'Contributor' }),
      'Jane'
    )
    await session.user.click(
      await screen.findByRole('option', { name: 'Jane · Research' })
    )
    await session.user.click(dialog.getByRole('button', { name: 'Save' }))
    await waitFor(() =>
      expect(session.put).toHaveBeenCalledExactlyOnceWith(
        '/api/insights/admin/costs/accounts/channel%3A5/months/2026-10',
        {
          contributor_user_id: 9,
          payment_method: 'subscription',
          actual_cost: null,
          notes: '',
        }
      )
    )
  })

  it('stops contributions only after confirmation and invalidates Insights after success', async () => {
    const session = await setup(admin)
    const departmentKey = [...INSIGHTS_QUERY_KEY, 'department-details-test']
    session.client.setQueryData(departmentKey, {})
    const row = within(await screen.findByRole('row', { name: /Shared Pro/ }))
    await session.user.click(row.getByRole('button', { name: 'Edit' }))
    await session.user.click(
      screen.getByRole('button', { name: 'Stop contributing after this month' })
    )
    const confirmation = within(await screen.findByRole('alertdialog'))
    expect(
      confirmation.getByText('Exclude Shared Pro from cost data after 2026-10?')
    ).toBeVisible()
    expect(session.post).not.toHaveBeenCalled()
    await session.user.click(
      confirmation.getByRole('button', { name: 'Stop contribution' })
    )
    await waitFor(() =>
      expect(session.post).toHaveBeenCalledExactlyOnceWith(
        '/api/insights/admin/costs/accounts/channel%3A11/stop',
        { month: '2026-10' }
      )
    )
    await waitFor(() => expect(session.requests()).toHaveLength(2))
    expect(session.client.getQueryState(departmentKey)?.isInvalidated).toBe(
      true
    )
  })

  it('retains the draft and refreshes Insights after a failed save', async () => {
    const session = await setup(admin)
    session.put.mockResolvedValueOnce({
      data: { success: false, message: 'Review the amount', data: null },
    })
    const row = within(await screen.findByRole('row', { name: /Shared Pro/ }))
    await session.user.click(row.getByRole('button', { name: 'Edit' }))
    const dialog = within(await screen.findByRole('dialog'))
    const amount = dialog.getByLabelText('Actual cost (USD)')
    await session.user.type(amount, '0.00')
    await session.user.click(dialog.getByRole('button', { name: 'Save' }))

    expect(await dialog.findByRole('alert')).toHaveTextContent(
      'Review the amount'
    )
    expect(amount).toHaveValue('0.00')
    expect(session.put).toHaveBeenCalledWith(
      '/api/insights/admin/costs/accounts/channel%3A11/months/2026-10',
      {
        contributor_user_id: 9,
        payment_method: 'subscription',
        actual_cost: '0.00',
        notes: '',
      }
    )
    expect(session.requests()).toHaveLength(2)
  })

  it('disables changes for accounts deleted before the viewed month', async () => {
    const session = await setup(admin)
    const row = within(
      await screen.findByRole('row', { name: /Archived Zero/ })
    )
    await session.user.click(row.getByRole('button', { name: 'Edit' }))
    const dialog = within(await screen.findByRole('dialog'))
    expect(
      dialog.getByRole('button', { name: 'Stop contributing after this month' })
    ).toBeDisabled()
    expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled()
  })
})
