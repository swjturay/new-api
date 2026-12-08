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
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'

import { departmentQueries } from '../api'
import { useInsights } from '../components/insights-context'
import type { DepartmentFilters } from '../types'
import {
  clampDepartmentStart,
  HISTORY_START,
  MIN_DEPARTMENT_DATE,
} from './analytics'
import { DepartmentMetrics, DepartmentPerformance } from './department-metrics'
import { DepartmentToolbar } from './department-toolbar'
import {
  HeavyUsersChart,
  ModelFamilyChart,
  MonthlyActualCostChart,
} from './detail-charts'
import { AudienceCharts, DepartmentTokenTrend } from './overview-charts'

const DEFAULT_FILTERS: DepartmentFilters = {
  from: HISTORY_START,
  to: '',
  granularity: 'month',
  departments: [],
  models: [],
}

export function DepartmentInsightsPage() {
  const { t } = useTranslation()
  const { bootstrap, enabled, scope } = useInsights()
  const [changes, setChanges] = useState<Partial<DepartmentFilters>>({})
  const [performanceModel, setPerformanceModel] = useState('')
  const requested = { ...DEFAULT_FILTERS, to: bootstrap.today, ...changes }
  const to =
    requested.to && requested.to < MIN_DEPARTMENT_DATE
      ? MIN_DEPARTMENT_DATE
      : requested.to
  const filters = {
    ...requested,
    from: clampDepartmentStart(requested.from, to),
    to,
  }
  const invalidDates =
    !filters.from ||
    !filters.to ||
    filters.from > filters.to ||
    filters.to > bootstrap.today
  const queries = departmentQueries(scope, filters, performanceModel)
  const overview = useQuery({
    ...queries.overview,
    enabled: enabled && !invalidDates,
  })
  const details = useQuery({
    ...queries.details,
    enabled: enabled && !invalidDates,
  })

  return (
    <div className='insights-page-stack'>
      <DepartmentToolbar
        bootstrap={bootstrap}
        filters={filters}
        invalidDates={invalidDates}
        onChange={(patch) =>
          setChanges((current) => ({ ...current, ...patch }))
        }
      />
      {!invalidDates && (
        <>
          {overview.isError && (
            <div className='insights-panel'>
              <ErrorState
                title={t('Unable to load department overview')}
                onRetry={() => void overview.refetch()}
              />
            </div>
          )}
          {overview.isPending && (
            <div role='status' className='insights-panel'>
              <LoadingState />
            </div>
          )}
          {overview.data && <AudienceCharts overview={overview.data} />}

          {details.isError && (
            <div className='insights-panel'>
              <ErrorState
                title={t('Unable to load department details')}
                onRetry={() => void details.refetch()}
              />
            </div>
          )}
          {details.isPending && (
            <div role='status' className='insights-panel'>
              <LoadingState />
            </div>
          )}
          {(overview.data || details.data) && (
            <div className='grid items-stretch gap-[18px] xl:grid-cols-2'>
              {overview.data && (
                <DepartmentTokenTrend
                  overview={overview.data}
                  granularity={filters.granularity}
                />
              )}
              {details.data && (
                <MonthlyActualCostChart
                  series={details.data.monthly_actual_cost}
                  currentMonth={bootstrap.today.slice(0, 7)}
                />
              )}
            </div>
          )}
          {details.data && (
            <div className='grid items-stretch gap-[18px] xl:grid-cols-2'>
              <HeavyUsersChart details={details.data} />
              <ModelFamilyChart series={details.data.model_series} />
            </div>
          )}
          {overview.data && (
            <DepartmentMetrics summary={overview.data.summary} />
          )}
          <DepartmentPerformance
            models={bootstrap.models}
            selected={performanceModel}
            onSelect={setPerformanceModel}
            data={
              details.isPlaceholderData ? undefined : details.data?.performance
            }
          />
        </>
      )}
    </div>
  )
}
