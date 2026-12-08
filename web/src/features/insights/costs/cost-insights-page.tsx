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
import { useCallback, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useDebounce } from '@/hooks/use-debounce'

import { costDashboardQuery } from '../api'
import { useInsights } from '../components/insights-context'
import { InsightsSelect } from '../components/insights-select'
import { CostAccountDialog } from './cost-account-dialog'
import { CostAccountTable } from './cost-account-table'
import { CostDepartments } from './cost-departments'
import { paymentLabel, statusLabel } from './cost-display'
import { CostOverview, CostTrend } from './cost-overview'
import {
  COST_PAYMENT_METHODS,
  type CostAccountItem,
  type CostFilters,
} from './types'

const MIN_MONTH = '2026-06'

export function CostInsightsPage(props: { canEdit: boolean }) {
  const { t } = useTranslation()
  const { bootstrap, enabled, scope } = useInsights()
  const currentMonth = bootstrap.today.slice(0, 7)
  const monthId = useId()
  const [filters, setFilters] = useState<CostFilters>(() => ({
    month: currentMonth,
    department: '',
    platform: '',
    q: '',
    contributor: '',
    payment_method: '',
    status: '',
    completeness: '',
    registration: '',
    page: 1,
    page_size: 20,
  }))
  const [editing, setEditing] = useState<{
    account: CostAccountItem
    month: string
  } | null>(null)
  const search = useDebounce(filters.q, 250)
  const contributor = useDebounce(filters.contributor, 250)
  const searchPending =
    search !== filters.q || contributor !== filters.contributor
  const query = useQuery({
    ...costDashboardQuery(scope, filters),
    enabled: enabled && !searchPending,
  })
  const data = query.data
  const editAccount = useCallback(
    (account: CostAccountItem) => {
      if (data) setEditing({ account, month: data.month })
    },
    [data]
  )
  const setFilter = <K extends keyof CostFilters>(
    key: K,
    value: CostFilters[K]
  ) => {
    setFilters((previous) => ({ ...previous, page: 1, [key]: value }))
  }
  const all = { value: '', label: t('All') }

  return (
    <div className='insights-page-stack'>
      <header className='insights-page-heading'>
        <div>
          <div className='flex items-center gap-3'>
            <h1>{t('Cost Data')}</h1>
            {data?.in_progress && !query.isPlaceholderData && (
              <span className='insights-badge insights-badge--progress'>
                {t('This month is in progress')}
              </span>
            )}
          </div>
        </div>
      </header>

      <section className='insights-filter-toolbar flex flex-wrap items-center gap-3'>
        <div className='flex items-center gap-2'>
          <Label
            className='text-muted-foreground text-xs font-semibold'
            htmlFor={monthId}
          >
            {t('Cost month')}
          </Label>
          <Input
            id={monthId}
            type='month'
            min={MIN_MONTH}
            max={currentMonth}
            value={filters.month}
            onChange={(event) => {
              const month = event.target.value
              if (month >= MIN_MONTH && month <= currentMonth) {
                setFilter('month', month)
              }
            }}
            className='h-[34px] w-auto'
          />
        </div>
        <InsightsSelect
          label={t('Contribution department')}
          value={filters.department}
          items={[all, ...(data?.dimensions.departments ?? [])]}
          onChange={(value) => setFilter('department', value)}
        />
        <InsightsSelect
          label={t('Platform')}
          value={filters.platform}
          items={[
            all,
            ...(data?.dimensions.platforms ?? []).map((value) => ({
              value,
              label: value,
            })),
          ]}
          onChange={(value) => setFilter('platform', value)}
        />
        {(query.isPlaceholderData || searchPending) && (
          <span role='status' className='text-muted-foreground text-xs'>
            {t('Loading...')}
          </span>
        )}
      </section>

      {query.isError && (
        <div className='insights-panel'>
          <ErrorState onRetry={() => void query.refetch()} />
        </div>
      )}
      {query.isPending && (
        <div role='status' className='insights-panel'>
          <LoadingState />
        </div>
      )}
      {data && (
        <>
          <CostOverview summary={data.summary} />
          <CostTrend trend={data.trend} />
          <CostDepartments data={data} />
          <section className='insights-panel insights-panel--flush min-w-0'>
            <div className='border-b border-[var(--ins-border)] p-4'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <h2 className='m-0 text-base font-semibold'>
                  {t('Monthly accounts')}
                </h2>
                <span className='text-muted-foreground text-xs tabular-nums'>
                  {data.accounts.total}
                </span>
              </div>
              <div className='mt-3 flex flex-wrap items-center gap-2'>
                <Input
                  type='search'
                  aria-label={t('Account name or key')}
                  placeholder={t('Account name or key')}
                  value={filters.q}
                  onChange={(event) => setFilter('q', event.target.value)}
                  className='h-[34px] w-full sm:w-48'
                />
                <Input
                  type='search'
                  aria-label={t('Contributor')}
                  placeholder={t('Contributor')}
                  value={filters.contributor}
                  onChange={(event) =>
                    setFilter('contributor', event.target.value)
                  }
                  className='h-[34px] w-full sm:w-40'
                />
                <InsightsSelect
                  label={t('Payment method')}
                  value={filters.payment_method}
                  items={[
                    all,
                    ...COST_PAYMENT_METHODS.map((value) => ({
                      value,
                      label: paymentLabel(t, value),
                    })),
                  ]}
                  onChange={(value) => setFilter('payment_method', value)}
                />
                <InsightsSelect
                  label={t('Account status')}
                  value={filters.status}
                  items={[
                    all,
                    ...Array.from(
                      new Set([
                        'active',
                        'disabled',
                        'archived',
                        ...data.dimensions.statuses,
                      ]),
                      (value) => ({ value, label: statusLabel(t, value) })
                    ),
                  ]}
                  onChange={(value) => setFilter('status', value)}
                />
                <InsightsSelect
                  label={t('Cost entry completeness')}
                  value={filters.completeness}
                  items={[
                    all,
                    { value: 'completed', label: t('Entered') },
                    { value: 'missing', label: t('Not entered') },
                  ]}
                  onChange={(value) => setFilter('completeness', value)}
                />
                <InsightsSelect
                  label={t('Registration status')}
                  value={filters.registration}
                  items={[
                    all,
                    {
                      value: 'registered',
                      label: t('Registered contribution'),
                    },
                    { value: 'unregistered', label: t('Unregistered') },
                  ]}
                  onChange={(value) => setFilter('registration', value)}
                />
              </div>
            </div>
            <div className='p-4'>
              <CostAccountTable
                accounts={data.accounts}
                canEdit={props.canEdit}
                updating={query.isPlaceholderData || searchPending}
                timezone={bootstrap.timezone}
                onEdit={editAccount}
                onPageChange={(page) => setFilter('page', page)}
                onPageSizeChange={(size) => setFilter('page_size', size)}
              />
            </div>
          </section>
          {props.canEdit && editing && (
            <CostAccountDialog
              account={editing.account}
              enabled={enabled}
              month={editing.month}
              contributors={data.dimensions.contributors}
              onClose={() => setEditing(null)}
            />
          )}
        </>
      )}
    </div>
  )
}
