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
import { useId, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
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
  columns: (string | { id: string; label: string })[]
  children?: ReactNode
}) {
  const heading = useId()
  return (
    <Card className='min-w-0 gap-3'>
      <CardHeader>
        <CardTitle>
          <h2 id={heading}>{props.title}</h2>
        </CardTitle>
      </CardHeader>
      <CardContent>
        {props.children ? (
          <Table aria-labelledby={heading}>
            <TableHeader>
              <TableRow>
                {props.columns.map((column, index) => (
                  <TableHead
                    key={typeof column === 'string' ? column : column.id}
                    scope='col'
                    className={index === 0 ? undefined : 'text-end'}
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
      </CardContent>
    </Card>
  )
}

export function CostDepartments(props: { data: CostDashboard }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = usdFormatter(locale)
  return (
    <>
      <div className='grid gap-4 2xl:grid-cols-3'>
        <div className='min-w-0 2xl:col-span-2'>
          <CostTableCard
            title={t('Contribution departments')}
            columns={[
              t('Department'),
              t('Contributors'),
              t('Accounts'),
              t('Requests'),
              t('Tokens'),
              t('Estimated price'),
              t('Actual cost'),
              t('Cost savings'),
              t('Completeness'),
            ]}
          >
            {props.data.contribution_departments.length > 0 &&
              props.data.contribution_departments.map((row) => (
                <TableRow key={row.id}>
                  <TableHead scope='row'>{row.name}</TableHead>
                  <TableCell className='text-end'>
                    {formatNumber(row.contributor_count, locale)}
                  </TableCell>
                  <TableCell className='text-end'>
                    {formatNumber(row.account_count, locale)}
                  </TableCell>
                  <TableCell className='text-end'>
                    {formatNumber(row.request_count, locale)}
                  </TableCell>
                  <TableCell className='text-end'>
                    {formatNumber(row.tokens, locale)}
                  </TableCell>
                  <TableCell className='text-end'>
                    {money(row.platform_cost)}
                  </TableCell>
                  <TableCell className='text-end'>
                    {money(row.actual_cost)}
                  </TableCell>
                  <TableCell
                    className={cn('text-end', savingsColor(row.savings))}
                  >
                    {money(row.savings)}
                  </TableCell>
                  <TableCell className='text-end'>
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
        <CostTableCard
          title={t('Usage departments')}
          columns={[
            t('Department'),
            t('Requests'),
            t('Tokens'),
            t('Estimated price'),
          ]}
        >
          {props.data.usage_departments.length > 0 &&
            props.data.usage_departments.map((row) => (
              <TableRow key={row.id}>
                <TableHead scope='row'>{row.name}</TableHead>
                <TableCell className='text-end'>
                  {formatNumber(row.request_count, locale)}
                </TableCell>
                <TableCell className='text-end'>
                  {formatNumber(row.tokens, locale)}
                </TableCell>
                <TableCell className='text-end'>
                  {money(row.platform_cost)}
                </TableCell>
              </TableRow>
            ))}
        </CostTableCard>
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
      title={t('Department cost flow')}
      columns={[
        t('Contribution department → Usage department'),
        ...matrix.destinations.map(([id, label]) => ({ id, label })),
      ]}
    >
      {matrix.sources.size > 0 &&
        Array.from(matrix.sources, ([id, source]) => (
          <TableRow key={id}>
            <TableHead scope='row'>{source}</TableHead>
            {matrix.destinations.map(([destination]) => {
              const value = matrix.costs.get(id)?.get(destination)
              const intensity =
                value && matrix.maximum ? (value / matrix.maximum) * 24 : 0
              return (
                <TableCell
                  key={destination}
                  className='text-end'
                  style={
                    intensity > 0
                      ? {
                          backgroundColor: `color-mix(in oklab, var(--chart-1) ${intensity}%, transparent)`,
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
