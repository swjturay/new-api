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
import {
  CancelledError,
  hashKey,
  keepPreviousData,
  queryOptions,
  type QueryClient,
} from '@tanstack/react-query'
import { isAxiosError } from 'axios'

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { selectCanViewInsights } from './access'
import type { CostDashboard, CostFilters, CostMonthRecord } from './costs/types'
import type {
  DepartmentDetails,
  DepartmentFilters,
  DepartmentOverview,
  InsightsBootstrap,
} from './types'

type ApiResponse<T> = { success: boolean; message: string; data: T }

export const INSIGHTS_QUERY_KEY = ['insights'] as const
export const INSIGHTS_REFRESH_MS = 60_000

export function clearInsightsQueries(client: QueryClient): void {
  void client.cancelQueries({ queryKey: INSIGHTS_QUERY_KEY })
  client.removeQueries({ queryKey: INSIGHTS_QUERY_KEY })
}

export function isAccessDenied(error: unknown): boolean {
  return isAxiosError(error) && error.response?.status === 403
}

async function getInsights<T>(
  path: string,
  client: QueryClient,
  signal: AbortSignal,
  params?: URLSearchParams
): Promise<T> {
  const initial = useAuthStore.getState()
  if (!selectCanViewInsights(initial)) throw new CancelledError()
  const sameSession = () => {
    const current = useAuthStore.getState().auth
    return (
      current.user?.id === initial.auth.user?.id &&
      current.session?.sid === initial.auth.session?.sid
    )
  }
  try {
    const response = await api.get<ApiResponse<T>>(`/api/insights/${path}`, {
      params,
      signal,
      disableDuplicate: true,
      skipErrorHandler: true,
    })
    if (
      signal.aborted ||
      !sameSession() ||
      !selectCanViewInsights(useAuthStore.getState())
    ) {
      throw new CancelledError()
    }
    return requireServerSuccess(response.data).data
  } catch (error) {
    if (isAccessDenied(error) && !signal.aborted && sameSession()) {
      useAuthStore.getState().auth.denyInsights()
      clearInsightsQueries(client)
    }
    throw error
  }
}

const insightsQueryBehavior = {
  staleTime: Infinity,
  gcTime: 0,
  retry: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  meta: { errorToast: false },
} as const

export const insightsBootstrap = (scope: string) =>
  queryOptions({
    ...insightsQueryBehavior,
    queryKey: [...INSIGHTS_QUERY_KEY, scope, 'bootstrap'],
    queryFn: ({ client, signal }) =>
      getInsights<InsightsBootstrap>('bootstrap', client, signal),
  })

export function departmentQueries(
  scope: string,
  filters: DepartmentFilters,
  performanceModel: string
) {
  const params = new URLSearchParams({
    from: filters.from,
    to: filters.to,
    granularity: filters.granularity,
  })
  for (const department of [...filters.departments].sort()) {
    params.append('departments', department)
  }
  for (const model of [...filters.models].sort()) {
    params.append('models', model)
  }
  const filterKey = params.toString()
  const detailsParams = new URLSearchParams(params)
  if (performanceModel) {
    detailsParams.set('performance_model', performanceModel)
  }
  const detailsKey = [
    ...INSIGHTS_QUERY_KEY,
    scope,
    'departments',
    'details',
    filterKey,
  ] as const

  return {
    overview: queryOptions({
      ...insightsQueryBehavior,
      queryKey: [
        ...INSIGHTS_QUERY_KEY,
        scope,
        'departments',
        'overview',
        filterKey,
      ],
      queryFn: ({ client, signal }) =>
        getInsights<DepartmentOverview>(
          'departments/overview',
          client,
          signal,
          params
        ),
    }),
    details: queryOptions({
      ...insightsQueryBehavior,
      queryKey: [...detailsKey, performanceModel] as const,
      placeholderData: (previous: DepartmentDetails | undefined, query) =>
        query && hashKey(query.queryKey.slice(0, -1)) === hashKey(detailsKey)
          ? previous
          : undefined,
      queryFn: ({ client, signal }) =>
        getInsights<DepartmentDetails>(
          'departments/details',
          client,
          signal,
          detailsParams
        ),
    }),
  }
}

export function costDashboardQuery(scope: string, filters: CostFilters) {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(filters)) {
    if (value !== '') params.set(key, String(value))
  }
  return queryOptions({
    ...insightsQueryBehavior,
    queryKey: [...INSIGHTS_QUERY_KEY, scope, 'costs', params.toString()],
    placeholderData: keepPreviousData,
    queryFn: ({ client, signal }) =>
      getInsights<CostDashboard>('costs', client, signal, params),
  })
}

export async function saveCostMonth(
  accountKey: string,
  month: string,
  record: CostMonthRecord
) {
  const { data } = await api.put<ApiResponse<unknown>>(
    `/api/insights/admin/costs/accounts/${encodeURIComponent(accountKey)}/months/${month}`,
    record
  )
  requireServerSuccess(data)
}

export async function stopCostContribution(accountKey: string, month: string) {
  const { data } = await api.post<ApiResponse<unknown>>(
    `/api/insights/admin/costs/accounts/${encodeURIComponent(accountKey)}/stop`,
    { month }
  )
  requireServerSuccess(data)
}
