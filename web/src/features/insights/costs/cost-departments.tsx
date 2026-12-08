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
import { Building2, SquareArrowOutUpRight, WalletCards } from 'lucide-react'
import { useId, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { completionCount, savingsColor, usdFormatter } from './cost-display'
import type { CostDashboard } from './types'

function CostTableCard(props: {
  title: string
  icon: ReactNode
  columns: (string | { id: string; label: string })[]
  children?: ReactNode
}) {
  const heading = useId()
  return (
    <section className='insights-panel min-w-0 overflow-hidden'>
      <div className='flex items-center gap-3'>
        <span className='insights-section-icon insights-section-icon--secondary'>
          {props.icon}
        </span>
        <h2 id={heading} className='m-0 text-base font-semibold'>
          {props.title}
        </h2>
      </div>
      <div className='mt-4 overflow-auto'>
        {props.children ? (
          <Table aria-labelledby={heading} className='insights-cost-table'>
            <TableHeader>
              <TableRow>
                {props.columns.map((column, index) => (
                  <TableHead
                    key={typeof column === 'string' ? column : column.id}
                    scope='col'
                    className={index === 0 ? 'text-start' : 'text-end'}
                  >
                    {typeof column === 'string' ? column : column.label}
                  </TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>{props.children}</TableBody>
          </Table>
        ) : (
          <EmptyState />
        )}
      </div>
    </section>
  )
}

export function CostDepartments(props: { data: CostDashboard }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = usdFormatter(locale)
  return (
    <>
      <div className='grid items-stretch gap-[18px] xl:grid-cols-12'>
        <div className='min-w-0 xl:col-span-8'>
          <CostTableCard
            icon={<WalletCards aria-hidden='true' />}
            title={t('Contribution departments')}
            columns={[
              t('Department'),
              t('Contributors'),
              t('Contributing accounts'),
              t('Request count'),
              t('Total Tokens'),
              t('Estimated price'),
              t('Recorded actual cost'),
              t('Cost savings'),
              t('Cost entry completeness'),
            ]}
          >
            {props.data.contribution_departments.length > 0 &&
              props.data.contribution_departments.map((row) => (
                <TableRow key={row.id}>
                  <TableCell className='font-semibold'>{row.name}</TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatNumber(row.contributor_count, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatNumber(row.account_count, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatNumber(row.request_count, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatNumber(row.tokens, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {money(row.platform_cost)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {money(row.actual_cost)}
                  </TableCell>
                  <TableCell
                    className={cn(
                      'text-end font-medium tabular-nums',
                      savingsColor(row.savings)
                    )}
                  >
                    {money(row.savings)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {completionCount(
                      row.completed_accounts,
                      row.total_accounts,
                      locale
                    )}
                  </TableCell>
                </TableRow>
              ))}
          </CostTableCard>
        </div>
        <div className='min-w-0 xl:col-span-4'>
          <CostTableCard
            icon={<Building2 aria-hidden='true' />}
            title={t('Usage departments')}
            columns={[
              t('Department'),
              t('Request count'),
              t('Total Tokens'),
              t('Estimated price'),
            ]}
          >
            {props.data.usage_departments.length > 0 &&
              props.data.usage_departments.map((row) => (
                <TableRow key={row.id}>
                  <TableCell className='font-semibold'>{row.name}</TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatNumber(row.request_count, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {formatNumber(row.tokens, locale)}
                  </TableCell>
                  <TableCell className='text-end tabular-nums'>
                    {money(row.platform_cost)}
                  </TableCell>
                </TableRow>
              ))}
          </CostTableCard>
        </div>
      </div>
      <CostFlowMatrix flows={props.data.flows} />
    </>
  )
}

function CostFlowMatrix(props: { flows: CostDashboard['flows'] }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = usdFormatter(locale)
  const matrix = useMemo(() => {
    const sources = new Map<string, string>()
    const destinations = new Map<string, string>()
    const costs = new Map<string, Map<string, number>>()
    let maximum = 0
    for (const flow of props.flows) {
      const source = flow.contribution_department_id
      const destination = flow.usage_department_id
      sources.set(source, flow.contribution_department)
      destinations.set(destination, flow.usage_department)
      const row = costs.get(source) ?? new Map<string, number>()
      costs.set(source, row)
      const cost = (row.get(destination) ?? 0) + Number(flow.platform_cost)
      row.set(destination, cost)
      maximum = Math.max(maximum, cost)
    }
    return {
      sources,
      destinations: [...destinations],
      costs,
      maximum,
    }
  }, [props.flows])

  return (
    <CostTableCard
      icon={<SquareArrowOutUpRight aria-hidden='true' />}
      title={t('Department cost flow')}
      columns={[
        t('Contribution department → Usage department'),
        ...matrix.destinations.map(([id, label]) => ({ id, label })),
      ]}
    >
      {matrix.sources.size > 0 &&
        Array.from(matrix.sources, ([id, source]) => (
          <TableRow key={id}>
            <TableHead scope='row' className='font-semibold'>
              {source}
            </TableHead>
            {matrix.destinations.map(([destination]) => {
              const value = matrix.costs.get(id)?.get(destination)
              const intensity =
                value && matrix.maximum
                  ? Math.round((value / matrix.maximum) * 34)
                  : 0
              return (
                <TableCell
                  key={destination}
                  className='text-end tabular-nums'
                  style={
                    intensity > 0
                      ? {
                          backgroundColor: `color-mix(in srgb, var(--ins-secondary) ${intensity}%, var(--ins-surface-subtle))`,
                        }
                      : undefined
                  }
                >
                  {value === undefined ? '—' : money(value)}
                </TableCell>
              )
            })}
          </TableRow>
        ))}
    </CostTableCard>
  )
}
