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
import { Badge } from '@/components/ui/badge'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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
    <div className='grid min-w-0 gap-4'>
      <header className='flex flex-wrap items-center gap-2'>
        <h2 className='text-xl font-semibold tracking-tight'>
          {t('Cost Data')}
        </h2>
        {data?.in_progress && !query.isPlaceholderData && (
          <Badge variant='secondary'>{t('This month is in progress')}</Badge>
        )}
      </header>

      <div className='bg-card flex flex-wrap items-center gap-3 rounded-xl border p-3'>
        <div className='flex items-center gap-2'>
          <Label className='text-muted-foreground text-xs' htmlFor={monthId}>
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
            className='w-auto'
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
      </div>

      {query.isError && <ErrorState onRetry={() => void query.refetch()} />}
      {query.isPending && (
        <div role='status'>
          <LoadingState />
        </div>
      )}
      {data && (
        <>
          <CostOverview summary={data.summary} />
          <CostTrend trend={data.trend} />
          <CostDepartments data={data} />
          <Card className='min-w-0'>
            <CardHeader>
              <CardTitle>
                <h2>{t('Monthly accounts')}</h2>
              </CardTitle>
            </CardHeader>
            <CardContent className='space-y-4'>
              <div className='flex flex-wrap items-center gap-3'>
                <Input
                  type='search'
                  aria-label={t('Account name or key')}
                  placeholder={t('Account name or key')}
                  value={filters.q}
                  onChange={(event) => setFilter('q', event.target.value)}
                  className='w-full sm:w-48'
                />
                <Input
                  type='search'
                  aria-label={t('Contributor')}
                  placeholder={t('Contributor')}
                  value={filters.contributor}
                  onChange={(event) =>
                    setFilter('contributor', event.target.value)
                  }
                  className='w-full sm:w-40'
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
              <CostAccountTable
                accounts={data.accounts}
                canEdit={props.canEdit}
                updating={query.isPlaceholderData || searchPending}
                timezone={bootstrap.timezone}
                onEdit={editAccount}
                onPageChange={(page) => setFilter('page', page)}
                onPageSizeChange={(size) => setFilter('page_size', size)}
              />
            </CardContent>
          </Card>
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
