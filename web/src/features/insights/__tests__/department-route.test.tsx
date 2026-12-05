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
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ISpec } from '@visactor/vchart'
import { AxiosError } from 'axios'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { USER_STATUS } from '@/features/users/constants'
import { useSidebarData } from '@/hooks/use-sidebar-data'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { INSIGHTS_QUERY_KEY } from '../api'
import { InsightsShell } from '../components/insights-shell'
import { DepartmentInsightsPage } from '../departments/department-insights-page'
import type {
  DepartmentDetails,
  DepartmentOverview,
  InsightsBootstrap,
} from '../types'

vi.mock('../components/insights-chart', () => ({
  default: ({ spec }: { spec: ISpec }) => {
    const data = Array.isArray(spec.data) ? spec.data[0] : undefined
    const values = data && 'values' in data ? data.values : undefined
    const tooltip =
      spec.type === 'bar' ? spec.tooltip?.dimension?.content : undefined
    const firstLine = Array.isArray(tooltip) ? tooltip[0] : undefined
    const format =
      firstLine && typeof firstLine === 'object' && 'value' in firstLine
        ? firstLine.value
        : undefined
    return (
      <div
        data-testid='chart-data'
        data-formatted-values={
          typeof format === 'function' && Array.isArray(values)
            ? JSON.stringify(values.map((datum) => format(datum)))
            : undefined
        }
      >
        {JSON.stringify(values)}
      </div>
    )
  },
}))

const allowed: AuthUser = {
  id: 4,
  username: 'analyst',
  role: ROLE.USER,
  insights_access: true,
}
const blocked = { ...allowed, insights_access: false }
const bootstrap: InsightsBootstrap = {
  timezone: 'Asia/Shanghai',
  generated_at: '2026-10-15T00:00:00+08:00',
  today: '2026-10-15',
  can_view_insights: true,
  is_admin: false,
  departments: [
    { value: '__unassigned__', label: '未分配' },
    { value: 'Research, AI', label: 'Research, AI' },
  ],
  models: [
    { id: 'gpt-5', name: 'GPT-5', platform: 'OpenAI' },
    { id: 'claude', name: 'Claude', platform: 'Anthropic' },
    { id: 'vendor,model', name: 'Vendor Model', platform: 'Vendor' },
  ],
  coverage: {
    start_date: '2026-07-01',
    end_date: '2026-10-15',
    has_sub2api_archive: false,
  },
}
const overview: DepartmentOverview = {
  summary: {
    total_members: 4,
    active_members: 2,
    request_count: 8,
    total_tokens: 103,
    daily_avg_tokens: 3.433333333333333,
    daily_per_capita_tokens: 0.8583333333333333,
    output_tokens: 33,
    output_token_ratio: 0.32,
    cache_hit_rate: null,
    natural_days: 30,
  },
  member_distribution: [],
  user_growth: [],
  series: [],
  coverage: {
    status: 'complete',
    start_date: '2026-07-01',
    end_date: '2026-10-15',
  },
}
const details: DepartmentDetails = {
  department_pareto: [],
  member_pareto: [],
  monthly_members: [],
  model_series: [],
  monthly_actual_cost: [],
  performance: {
    tpm: 3,
    rpm: 2,
    ttft_ms: 100,
    ttft_samples: 5,
    tpot_ms: null,
    tpot_samples: 0,
    window_minutes: 60,
  },
}
const clients: QueryClient[] = []

afterEach(() => {
  cleanup()
  clients.splice(0).forEach((client) => client.clear())
  useAuthStore.getState().auth.reset()
  vi.useRealTimers()
})

function TestLayout() {
  const sidebar = useSidebarData()
  return (
    <>
      <nav aria-label='Sidebar'>
        {sidebar.navGroups
          .flatMap((group) => group.items)
          .filter(
            (item) => 'url' in item && item.url === '/insights/departments'
          )
          .map((item) => (
            <a key={item.title} href='/insights/departments'>
              {item.title}
            </a>
          ))}
      </nav>
      <InsightsShell>
        <Outlet />
      </InsightsShell>
    </>
  )
}

async function setup(
  options: {
    user?: AuthUser
    self?: () => AuthUser | Promise<AuthUser>
    rejectDetails?: () => boolean
    monthlyActualCost?: () => DepartmentDetails['monthly_actual_cost']
    bootstrapAllowed?: boolean
  } = {}
) {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
  const user = options.user ?? allowed
  useAuthStore.getState().auth.setUser(user)
  const visibility = vi
    .spyOn(document, 'visibilityState', 'get')
    .mockReturnValue('visible')
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    let payload: unknown
    switch (url) {
      case '/api/user/self':
        payload = (await options.self?.()) ?? user
        break
      case '/api/insights/bootstrap':
        payload = {
          ...bootstrap,
          can_view_insights: options.bootstrapAllowed ?? true,
        }
        break
      case '/api/insights/departments/overview':
        payload = overview
        break
      case '/api/insights/departments/details':
        if (options.rejectDetails?.()) {
          throw Object.assign(new AxiosError('Forbidden'), {
            response: { status: 403 },
          })
        }
        payload = options.monthlyActualCost
          ? { ...details, monthly_actual_cost: options.monthlyActualCost() }
          : details
        break
      default:
        throw new Error(`Unexpected request: ${url}`)
    }
    return { data: { success: true, message: '', data: payload } }
  })
  const client = new QueryClient()
  clients.push(client)
  const i18n = createInstance()
  await i18n.init({ lng: 'en', fallbackLng: 'en', resources: {} })
  const root = createRootRoute()
  const layout = createRoute({
    getParentRoute: () => root,
    path: '/insights',
    component: TestLayout,
  })
  const departmentRoute = createRoute({
    getParentRoute: () => layout,
    path: 'departments',
    component: DepartmentInsightsPage,
  })
  const router = createRouter({
    routeTree: root.addChildren([layout.addChildren([departmentRoute])]),
    history: createMemoryHistory({ initialEntries: ['/insights/departments'] }),
  })
  await router.load()
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </I18nextProvider>
  )

  const searchParams = (endpoint: 'overview' | 'details') =>
    get.mock.calls
      .filter(([url]) => url === `/api/insights/departments/${endpoint}`)
      .map(([url, config]) => {
        const uri = api.getUri({ ...config, url })
        return new URL(uri, 'http://localhost').searchParams
      })

  return {
    client,
    visibility,
    selfRequests: () =>
      get.mock.calls.filter(([url]) => url === '/api/user/self'),
    insightsRequests: () =>
      get.mock.calls.filter(([url]) => url.startsWith('/api/insights/')),
    searchParams,
    params: (endpoint: 'overview' | 'details') =>
      searchParams(endpoint).map((params) => Object.fromEntries(params)),
  }
}

describe('department route access', () => {
  it.each([
    blocked,
    { ...allowed, status: USER_STATUS.DISABLED },
    { ...allowed, role: ROLE.ADMIN, status: USER_STATUS.DISABLED },
  ])('blocks direct visits and hides the sidebar link for %j', async (user) => {
    const session = await setup({ user })
    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'AI Infrastructure Insights' })
    ).not.toBeInTheDocument()
    expect(session.insightsRequests()).toEqual([])
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).toEqual([])
  })

  it('checks stale store permissions before requesting protected data', async () => {
    const session = await setup({ self: () => blocked })
    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(session.selfRequests()).toHaveLength(1)
    expect(session.insightsRequests()).toEqual([])
    expect(useAuthStore.getState().auth.insightsDenied).toBe(true)
  })

  it('blocks department requests when bootstrap returns a denial in a successful response', async () => {
    const session = await setup({ bootstrapAllowed: false })
    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(session.insightsRequests().map(([url]) => url)).toEqual([
      '/api/insights/bootstrap',
    ])
    await waitFor(() =>
      expect(
        session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
      ).toEqual([])
    )
    expect(useAuthStore.getState().auth.insightsDenied).toBe(false)
  })

  it.each([
    ['a network error', new AxiosError('Network Error')],
    [
      'HTTP 503',
      Object.assign(new AxiosError(), { response: { status: 503 } }),
    ],
    [
      'HTTP 401',
      Object.assign(new AxiosError(), { response: { status: 401 } }),
    ],
  ] as const)(
    'masks analytics and allows retry after foreground verification hits %s',
    async (_failure, error) => {
      let failure: AxiosError | undefined
      const session = await setup({
        self: () => {
          if (failure) throw failure
          return allowed
        },
      })
      expect(
        await screen.findByRole('heading', { name: 'Members and usage' })
      ).toBeVisible()
      const count = session.insightsRequests().length
      failure = error
      fireEvent(document, new Event('visibilitychange'))
      expect(
        await screen.findByText('Unable to verify Insights access')
      ).toBeVisible()
      expect(
        screen.queryByRole('heading', { name: 'Members and usage' })
      ).not.toBeInTheDocument()
      expect(session.insightsRequests()).toHaveLength(count)
      expect(useAuthStore.getState().auth.insightsDenied).toBe(false)

      failure = undefined
      await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
      expect(
        await screen.findByRole('heading', { name: 'Members and usage' })
      ).toBeVisible()
      expect(session.selfRequests()).toHaveLength(3)
    }
  )

  it('denies access and clears cached analytics after a foreground HTTP 403', async () => {
    let forbidden = false
    const session = await setup({
      self: () => {
        if (forbidden) {
          throw Object.assign(new AxiosError(), { response: { status: 403 } })
        }
        return allowed
      },
    })
    await screen.findByRole('heading', { name: 'Members and usage' })
    forbidden = true
    fireEvent(document, new Event('visibilitychange'))

    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(useAuthStore.getState().auth.insightsDenied).toBe(true)
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).toEqual([])
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()
  })

  it('queries the department view with the chosen filters and independent performance model', async () => {
    const session = await setup()
    const user = userEvent.setup()
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
    expect(
      screen.getByRole('link', { name: 'AI Infrastructure Insights' })
    ).toBeVisible()
    expect(screen.getByLabelText('Start date')).toHaveValue('2026-07-01')
    expect(screen.getByLabelText('End date')).toHaveValue('2026-10-15')
    expect(session.params('overview').at(-1)).toEqual({
      from: '2026-07-01',
      to: '2026-10-15',
      granularity: 'month',
    })

    await user.click(screen.getByRole('button', { name: 'Last 7 days' }))
    await user.click(screen.getByRole('button', { name: 'By week' }))
    await user.type(
      screen.getByRole('combobox', { name: 'Departments' }),
      'Unass'
    )
    const unassigned = await screen.findByRole('option', { name: 'Unassigned' })
    await user.click(unassigned)
    await waitFor(() =>
      expect(session.params('details').at(-1)).toMatchObject({
        departments: '__unassigned__',
      })
    )
    await user.type(screen.getByRole('combobox', { name: 'Models' }), 'GPT')
    const gpt = await screen.findByRole('option', { name: 'GPT-5' })
    await user.click(gpt)
    await waitFor(() =>
      expect(session.params('details').at(-1)).toMatchObject({
        models: 'gpt-5',
      })
    )

    const filters = {
      from: '2026-10-09',
      to: '2026-10-15',
      granularity: 'week',
      departments: '__unassigned__',
      models: 'gpt-5',
    }
    await waitFor(() =>
      expect(session.params('details').at(-1)).toEqual(filters)
    )
    const overviewCount = session.params('overview').length
    await user.click(await screen.findByRole('button', { name: 'Members' }))
    await user.click(
      screen.getByRole('combobox', { name: 'Performance model' })
    )
    await user.click(
      await screen.findByRole('option', { name: 'Claude · Anthropic' })
    )
    await waitFor(() =>
      expect(session.params('details').at(-1)).toEqual({
        ...filters,
        performance_model: 'claude',
      })
    )
    expect(session.params('overview')).toHaveLength(overviewCount)
    expect(session.params('overview').at(-1)).toEqual(filters)
    expect(screen.getByRole('button', { name: 'Members' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )

    const count = session.insightsRequests().length
    fireEvent.change(screen.getByLabelText('Start date'), {
      target: { value: '2026-10-16' },
    })
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Choose a valid date range'
    )
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()
    expect(session.insightsRequests()).toHaveLength(count)
  })

  it('rechecks at 60 seconds independently of refresh settings and clears the Insights cache on revocation', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    let self = allowed
    const session = await setup({ self: () => self })
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
    await userEvent.click(
      screen.getByRole('switch', { name: 'Auto-refresh every 60 seconds' })
    )
    expect(screen.getByRole('switch')).not.toBeChecked()
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).not.toHaveLength(0)
    const count = session.insightsRequests().length
    session.client.setQueryData(['status'], 'unrelated')
    self = blocked
    await act(() => vi.advanceTimersByTimeAsync(60_000))

    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()
    expect(session.selfRequests()).toHaveLength(2)
    expect(session.insightsRequests()).toHaveLength(count)
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).toEqual([])
    expect(session.client.getQueryData(['status'])).toBe('unrelated')
    expect(useAuthStore.getState().auth.user?.insights_access).toBe(false)
    expect(useAuthStore.getState().auth.insightsDenied).toBe(true)
  })

  it('masks cached analytics during a foreground check and clears them for a disabled user with Insights access', async () => {
    let self: AuthUser | Promise<AuthUser> = allowed
    const session = await setup({ self: () => self })
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
    const count = session.insightsRequests().length
    let resolveSelf: (user: AuthUser) => void = () => undefined
    self = new Promise((resolve) => {
      resolveSelf = resolve
    })
    session.visibility.mockReturnValue('hidden')
    fireEvent(document, new Event('visibilitychange'))
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()
    session.visibility.mockReturnValue('visible')
    fireEvent(document, new Event('visibilitychange'))

    expect(await screen.findByText('Checking Insights access…')).toBeVisible()
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()
    expect(session.insightsRequests()).toHaveLength(count)
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).not.toHaveLength(0)
    await act(async () =>
      resolveSelf({ ...allowed, status: USER_STATUS.DISABLED })
    )

    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(useAuthStore.getState().auth.insightsDenied).toBe(true)
    expect(useAuthStore.getState().auth.user?.status).toBe(USER_STATUS.DISABLED)
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).toEqual([])
  })

  it('sends each selected department and model as a repeated parameter, preserving commas', async () => {
    const session = await setup()
    const user = userEvent.setup()
    const select = async (label: string, text: string, option: string) => {
      await user.type(
        await screen.findByRole('combobox', { name: label }),
        text
      )
      await user.click(await screen.findByRole('option', { name: option }))
    }
    await select('Departments', 'Research', 'Research, AI')
    await select('Departments', 'Unass', 'Unassigned')
    await select('Models', 'Vendor', 'Vendor Model')
    await select('Models', 'GPT', 'GPT-5')

    await waitFor(() => {
      for (const endpoint of ['overview', 'details'] as const) {
        const params = session.searchParams(endpoint).at(-1)
        expect(params?.getAll('departments')).toEqual([
          'Research, AI',
          '__unassigned__',
        ])
        expect(params?.getAll('models')).toEqual(['gpt-5', 'vendor,model'])
      }
    })
  })

  it('clamps the date inputs and requests to the supported history and 1100 inclusive days', async () => {
    const session = await setup()
    const from = await screen.findByLabelText('Start date')
    const to = screen.getByLabelText('End date')
    expect(from).toHaveAttribute('min', '2020-01-01')
    expect(to).toHaveAttribute('min', '2020-01-01')

    fireEvent.change(from, { target: { value: '2023-10-11' } })
    expect(from).toHaveValue('2023-10-12')
    await waitFor(() =>
      expect(session.params('overview').at(-1)).toMatchObject({
        from: '2023-10-12',
        to: '2026-10-15',
      })
    )

    fireEvent.change(to, { target: { value: '2023-01-04' } })
    fireEvent.change(from, { target: { value: '2019-12-31' } })
    expect(from).toHaveValue('2020-01-01')
    await waitFor(() =>
      expect(session.params('overview').at(-1)).toMatchObject({
        from: '2020-01-01',
        to: '2023-01-04',
      })
    )

    fireEvent.change(to, { target: { value: '2019-12-31' } })
    expect(to).toHaveValue('2020-01-01')
    await waitFor(() =>
      expect(session.params('details').at(-1)).toMatchObject({
        from: '2020-01-01',
        to: '2020-01-01',
      })
    )
  })

  it('pauses data refresh while hidden and refreshes after a successful foreground check', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    const session = await setup()
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
    const count = session.insightsRequests().length
    session.visibility.mockReturnValue('hidden')
    fireEvent(document, new Event('visibilitychange'))
    await act(() => vi.advanceTimersByTimeAsync(60_000))

    expect(session.selfRequests()).toHaveLength(2)
    expect(session.insightsRequests()).toHaveLength(count)
    expect(
      screen.queryByRole('heading', { name: 'Members and usage' })
    ).not.toBeInTheDocument()

    session.visibility.mockReturnValue('visible')
    fireEvent(document, new Event('visibilitychange'))
    await waitFor(() =>
      expect(session.insightsRequests()).toHaveLength(count + 3)
    )
    expect(session.selfRequests()).toHaveLength(3)
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
  })

  it('requests a fresh bootstrap when the signed-in user changes', async () => {
    let self = allowed
    const session = await setup({ self: () => self })
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
    self = { ...allowed, id: 5 }
    act(() => useAuthStore.getState().auth.setUser(self))
    await waitFor(() =>
      expect(
        session
          .insightsRequests()
          .filter(([url]) => url === '/api/insights/bootstrap')
      ).toHaveLength(2)
    )
    expect(
      await screen.findByRole('heading', { name: 'Members and usage' })
    ).toBeVisible()
  })

  it('treats an Insights 403 as a session-scoped denial even for an administrator', async () => {
    let reject = false
    const session = await setup({
      user: { ...blocked, role: ROLE.ADMIN },
      rejectDetails: () => reject,
    })
    expect(
      await screen.findByRole('heading', {
        name: 'Department model performance',
      })
    ).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled()
    )
    reject = true
    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }))

    expect(await screen.findByText('Access Forbidden')).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'AI Infrastructure Insights' })
    ).not.toBeInTheDocument()
    expect(
      session.client.getQueriesData({ queryKey: INSIGHTS_QUERY_KEY })
    ).toEqual([])
    expect(useAuthStore.getState().auth.user?.role).toBe(ROLE.ADMIN)
    expect(useAuthStore.getState().auth.insightsDenied).toBe(true)
  })
})

it('plots confirmed monthly actual costs and totals after department details refresh', async () => {
  let monthlyActualCost: DepartmentDetails['monthly_actual_cost'] = []
  const session = await setup({ monthlyActualCost: () => monthlyActualCost })
  await screen.findByRole('heading', { name: 'Members and usage' })
  await waitFor(() => expect(session.params('details')).toHaveLength(1))
  expect(
    screen.queryByRole('img', { name: 'Monthly actual cost' })
  ).not.toBeInTheDocument()

  monthlyActualCost = [
    {
      month: '2026-10',
      actual_cost: 12.34,
      platform_cost: 40,
      completeness: 0.5,
    },
    { month: '2026-08', actual_cost: null, platform_cost: 17, completeness: 0 },
    { month: '2026-09', actual_cost: 0, platform_cost: 23, completeness: 1 },
  ]
  await session.client.invalidateQueries({ queryKey: INSIGHTS_QUERY_KEY })

  const chart = within(
    await screen.findByRole('img', { name: 'Monthly actual cost' })
  )
  const chartData = await chart.findByTestId('chart-data')
  expect(chartData).toHaveTextContent(
    '[{"bucket":"2026-09","value":0},{"bucket":"2026-10","value":12.34}]'
  )
  expect(chartData).toHaveAttribute(
    'data-formatted-values',
    '["$0.00","$12.34"]'
  )
  expect(screen.getByText('Total $12.34')).toBeVisible()
})

it('shows an empty cost chart until a month has a confirmed amount, including zero', async () => {
  let monthlyActualCost: DepartmentDetails['monthly_actual_cost'] = [
    { month: '2026-08', actual_cost: null, platform_cost: 17, completeness: 0 },
  ]
  const session = await setup({ monthlyActualCost: () => monthlyActualCost })

  expect(
    await screen.findByRole('heading', { name: 'Monthly actual cost' })
  ).toBeVisible()
  expect(
    screen.queryByRole('img', { name: 'Monthly actual cost' })
  ).not.toBeInTheDocument()
  expect(screen.queryByText('Total $0.00')).not.toBeInTheDocument()

  monthlyActualCost = [
    ...monthlyActualCost,
    { month: '2026-09', actual_cost: 0, platform_cost: 23, completeness: 1 },
  ]
  await session.client.invalidateQueries({ queryKey: INSIGHTS_QUERY_KEY })

  const chart = within(
    await screen.findByRole('img', { name: 'Monthly actual cost' })
  )
  expect(await chart.findByTestId('chart-data')).toHaveTextContent(
    '[{"bucket":"2026-09","value":0}]'
  )
  expect(screen.getByText('Total $0.00')).toBeVisible()
})
