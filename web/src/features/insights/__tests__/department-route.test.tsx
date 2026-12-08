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
import zhCN from '@/i18n/locales/zh.json'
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
    const label =
      'label' in spec && spec.label && !Array.isArray(spec.label)
        ? spec.label
        : undefined
    const categoryAxis =
      'axes' in spec &&
      spec.axes?.find((axis) => 'orient' in axis && axis.orient === 'bottom')
    const categoryLabel =
      categoryAxis && 'label' in categoryAxis && categoryAxis.label
    const valueAxis =
      'axes' in spec &&
      spec.axes?.find((axis) => 'orient' in axis && axis.orient === 'left')
    const axisFormat =
      valueAxis && 'label' in valueAxis && valueAxis.label?.formatMethod
    return (
      <div
        data-testid='chart-data'
        data-axis-ticks={
          axisFormat
            ? JSON.stringify(
                [
                  '0',
                  '0.1',
                  '10',
                  String(10_000 / 6.7),
                  String(20_000 / 6.7),
                ].map((tick) => axisFormat(tick))
              )
            : undefined
        }
        data-categories={
          categoryLabel && Array.isArray(values)
            ? JSON.stringify(
                values.map((datum) =>
                  categoryLabel.formatMethod?.(datum.bucket)
                )
              )
            : undefined
        }
        data-inner-radius={
          spec.type === 'pie' && 'innerRadius' in spec
            ? spec.innerRadius
            : undefined
        }
        data-stacked={
          spec.type === 'bar' && 'stack' in spec ? spec.stack : undefined
        }
        data-chart-type={spec.type}
        data-series-field={'seriesField' in spec ? spec.seriesField : undefined}
        data-labels={
          label?.visible && 'formatMethod' in label && Array.isArray(values)
            ? JSON.stringify(
                values.map((datum) => label.formatMethod?.('', datum))
              )
            : undefined
        }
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
    has_sub2api_archive: true,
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
    overview?: Partial<DepartmentOverview>
    details?: Partial<DepartmentDetails>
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
        payload = { ...overview, ...options.overview }
        break
      case '/api/insights/departments/details':
        if (options.rejectDetails?.()) {
          throw Object.assign(new AxiosError('Forbidden'), {
            response: { status: 403 },
          })
        }
        payload = options.monthlyActualCost
          ? {
              ...details,
              ...options.details,
              monthly_actual_cost: options.monthlyActualCost(),
            }
          : { ...details, ...options.details }
        break
      default:
        throw new Error(`Unexpected request: ${url}`)
    }
    return { data: { success: true, message: '', data: payload } }
  })
  const client = new QueryClient()
  clients.push(client)
  const i18n = createInstance()
  await i18n.init({ lng: 'en', fallbackLng: 'en', resources: { zhCN } })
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
    i18n,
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
    await user.click(
      within(
        await screen.findByRole('group', { name: 'Token trend chart type' })
      ).getByRole('button', { name: 'Line chart' })
    )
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
    expect(screen.getByRole('button', { name: 'Line chart' })).toHaveAttribute(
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
      screen.getByRole('button', { name: 'Account menu' })
    )
    const autoRefreshItem = await screen.findByRole('menuitemcheckbox', {
      name: 'Auto-refresh every 60 seconds',
    })
    await userEvent.click(autoRefreshItem)
    expect(autoRefreshItem).not.toBeChecked()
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

it('orders the five dashboard rows and hides normal archive coverage and Pareto', async () => {
  await setup()
  await screen.findByRole('heading', { name: 'Model usage share' })
  const names = [
    'User count',
    'Users by department',
    'R&D token consumption',
    'Monthly actual cost',
    'Top 10 users by tokens',
    'Model usage share',
    'Department overview',
    'Department model performance',
  ]
  const headings = screen
    .getAllByRole('heading', { level: 2 })
    .filter((heading) => names.includes(heading.textContent ?? ''))
  expect(headings.map((heading) => heading.textContent)).toEqual(names)
  for (const index of [0, 2, 4]) {
    const row = headings[index].closest('[data-slot="card"]')?.parentElement
    expect(row).toHaveClass('items-stretch', 'xl:grid-cols-2')
    expect(row).toContainElement(headings[index + 1])
  }
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(
    screen.queryByRole('heading', { name: 'Pareto analysis' })
  ).not.toBeInTheDocument()
})

it('does not show an incomplete coverage banner even when coverage is partial', async () => {
  await setup({
    overview: {
      coverage: {
        ...overview.coverage,
        status: 'partial',
        detail: 'July data is incomplete.',
      },
    },
  })
  expect(
    await screen.findByRole('heading', { name: 'Members and usage' })
  ).toBeVisible()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  expect(screen.queryByText('Incomplete data coverage')).not.toBeInTheDocument()
})

it('updates monthly growth and department ring labels when the interface language changes', async () => {
  const { i18n } = await setup({
    overview: {
      user_growth: [{ bucket: '2026-07-01', users: 56 }],
      member_distribution: [{ id: 'rd', name: 'R&D', count: 56 }],
    },
  })
  const growth = await within(
    await screen.findByRole('img', { name: 'User count' })
  ).findByTestId('chart-data')
  const distribution = await within(
    await screen.findByRole('img', { name: 'Users by department' })
  ).findByTestId('chart-data')
  expect(growth).toHaveAttribute('data-chart-type', 'area')
  expect(growth).toHaveAttribute('data-labels', '["56"]')
  expect(growth).toHaveAttribute('data-categories', '["Jul 2026"]')
  expect(distribution).toHaveAttribute('data-inner-radius', '0.45')
  expect(distribution).toHaveAttribute('data-labels', '[["R&D","56"]]')

  await act(() => i18n.changeLanguage('zhCN'))
  expect(screen.getByRole('img', { name: '用户数' })).toContainElement(growth)
  expect(growth).toHaveAttribute('data-categories', '["2026年07月"]')
  expect(distribution).toHaveAttribute('data-labels', '[["R&D","56人"]]')
})

it('uses month-filtered model ring labels and stacks all months in bar mode', async () => {
  await setup({
    details: {
      model_series: [
        {
          bucket: '2026-07-01',
          models: [
            {
              model_id: 'gpt-5',
              name: 'GPT-5',
              platform: 'OpenAI',
              total_tokens: 824,
              usage_count: 1,
            },
          ],
        },
        {
          bucket: '2026-08-01',
          models: [
            {
              model_id: 'claude',
              name: 'Claude',
              platform: 'Anthropic',
              total_tokens: 176,
              usage_count: 1,
            },
          ],
        },
      ],
    },
  })
  const chart = within(
    await screen.findByRole('img', { name: 'Model usage share' })
  )
  const data = await chart.findByTestId('chart-data')
  expect(data).toHaveAttribute('data-inner-radius', '0.45')
  expect(data).toHaveAttribute(
    'data-labels',
    '[["OpenAI","82.4%"],["Anthropic","17.6%"]]'
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: 'Model usage month' }))
  await user.click(await screen.findByRole('option', { name: 'Aug 2026' }))
  expect(data).toHaveAttribute('data-labels', '[["Anthropic","100%"]]')
  await user.click(
    within(
      screen.getByRole('group', { name: 'Model usage chart type' })
    ).getByRole('button', { name: 'Bar chart' })
  )
  expect(
    screen.queryByRole('combobox', { name: 'Model usage month' })
  ).not.toBeInTheDocument()
  expect(data).toHaveAttribute('data-stacked', 'true')
  expect(data).toHaveAttribute('data-series-field', 'name')
  expect(data).toHaveAttribute('data-categories', '["Jul 2026","Aug 2026"]')
})

it('labels the single aggregate token series and switches it from bars to a line', async () => {
  await setup({
    overview: {
      series: [
        {
          bucket: '2026-07-01',
          total_tokens: 59_200_000_000,
          output_tokens: 0,
          cache_hit_rate: null,
          departments: [
            { id: 'rd', name: 'R&D', total_tokens: 29_000_000_000 },
          ],
        },
      ],
    },
  })
  const chart = within(
    await screen.findByRole('img', { name: 'R&D token consumption' })
  )
  const data = await chart.findByTestId('chart-data')
  expect(data).toHaveAttribute('data-chart-type', 'bar')
  expect(data).not.toHaveAttribute('data-series-field')
  expect(data).toHaveTextContent(
    '[{"bucket":"2026-07-01","value":59200000000}]'
  )
  expect(data).toHaveAttribute('data-labels', '["59.2B"]')
  await userEvent.click(screen.getByRole('button', { name: 'Line chart' }))
  expect(data).toHaveAttribute('data-chart-type', 'line')
  expect(data).toHaveAttribute('data-labels', '["59.2B"]')
})

it('shows ranked users in an ordered list and switches to a specific month', async () => {
  await setup({
    details: {
      member_pareto: [
        {
          id: 1,
          name: 'Alex',
          department: 'R&D',
          tokens: 1000,
          ratio: 0.2,
          cumulative_ratio: 1,
        },
        {
          id: 2,
          name: 'Blair',
          department: 'Ops',
          tokens: 4000,
          ratio: 0.8,
          cumulative_ratio: 0.8,
        },
      ],
      monthly_members: [
        {
          bucket: '2026-07-01',
          members: [
            { id: 1, name: 'Alex', department: 'R&D', total_tokens: 1000 },
          ],
        },
      ],
    },
  })
  const list = await screen.findByRole('list', {
    name: 'Top 10 users by tokens',
  })
  expect(list.tagName).toBe('OL')
  const names = () =>
    within(list)
      .getAllByRole('button')
      .map((button) => button.getAttribute('aria-label'))
  expect(names()).toEqual([
    'Blair · Ops · Total Tokens: 4,000',
    'Alex · R&D · Total Tokens: 1,000',
  ])
  const user = userEvent.setup()
  await user.click(screen.getByRole('combobox', { name: 'Heavy user month' }))
  await user.click(await screen.findByRole('option', { name: 'Jul 2026' }))
  expect(names()).toEqual(['Alex · R&D · Total Tokens: 1,000'])
})

it('plots only closed confirmed costs and switches the default yuan display to USD', async () => {
  let monthlyActualCost: DepartmentDetails['monthly_actual_cost'] = []
  const session = await setup({ monthlyActualCost: () => monthlyActualCost })
  await screen.findByRole('heading', { name: 'Monthly actual cost' })
  expect(
    screen.queryByRole('img', { name: 'Monthly actual cost' })
  ).not.toBeInTheDocument()

  monthlyActualCost = [
    { month: '2026-10', actual_cost: 999, platform_cost: 40, completeness: 1 },
    { month: '2026-08', actual_cost: null, platform_cost: 17, completeness: 0 },
    { month: '2026-09', actual_cost: 0, platform_cost: 23, completeness: 1 },
    { month: '2026-07', actual_cost: 6760, platform_cost: 40, completeness: 1 },
  ]
  await session.client.invalidateQueries({ queryKey: INSIGHTS_QUERY_KEY })

  const chart = within(
    await screen.findByRole('img', { name: 'Monthly actual cost' })
  )
  const data = await chart.findByTestId('chart-data')
  expect(data).toHaveTextContent(
    '[{"bucket":"2026-07","value":6760},{"bucket":"2026-09","value":0}]'
  )
  expect(data).toHaveAttribute('data-formatted-values', '["¥4.53万","¥0.00万"]')
  expect(data).toHaveAttribute('data-labels', '["¥4.53万","¥0.00万"]')
  expect(data).toHaveAttribute(
    'data-axis-ticks',
    '["¥0","¥0.67","¥67","¥1万","¥2万"]'
  )
  expect(screen.getByText('¥4.53万')).toBeVisible()

  await userEvent.click(screen.getByRole('button', { name: 'US dollar' }))
  expect(data).toHaveAttribute('data-formatted-values', '["$6,760.00","$0.00"]')
  expect(data).toHaveAttribute('data-labels', '["$6.76K","$0.00"]')
  expect(screen.getByText('$6,760.00')).toBeVisible()
})
