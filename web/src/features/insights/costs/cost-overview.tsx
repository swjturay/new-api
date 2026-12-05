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
import type { ICommonChartSpec } from '@visactor/vchart'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { InsightsChartCard } from '../components/insights-chart-card'
import { formatMetric } from '../departments/analytics'
import { completionCount, savingsColor, usdFormatter } from './cost-display'
import type { CostDashboard } from './types'

export function CostOverview(props: { summary: CostDashboard['summary'] }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = usdFormatter(locale)
  const summary = props.summary
  const metrics = [
    {
      label: t('Contributors'),
      value: formatNumber(summary.contributor_count, locale),
    },
    {
      label: t('Contributing accounts'),
      value: formatNumber(summary.account_count, locale),
    },
    { label: t('Estimated price'), value: money(summary.platform_cost) },
    { label: t('Recorded actual cost'), value: money(summary.actual_cost) },
    {
      label: t('Cost savings'),
      value: money(summary.savings),
      color: savingsColor(summary.savings),
    },
    {
      label: t('Cost entry completeness'),
      value: formatMetric(
        summary.total_accounts
          ? summary.completed_accounts / summary.total_accounts
          : 0,
        locale,
        { percent: true }
      ),
      detail: completionCount(
        summary.completed_accounts,
        summary.total_accounts,
        locale
      ),
    },
  ]

  return (
    <section
      aria-label={t('Monthly cost overview')}
      className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-6'
    >
      {metrics.map((metric) => (
        <Card key={metric.label} className='min-w-0 gap-2'>
          <CardHeader>
            <CardTitle className='text-muted-foreground text-sm'>
              {metric.label}
            </CardTitle>
          </CardHeader>
          <CardContent>
            <p
              className={cn(
                'text-xl font-semibold tabular-nums break-words',
                metric.color
              )}
            >
              {metric.value}
            </p>
            {metric.detail && (
              <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
                {metric.detail}
              </p>
            )}
          </CardContent>
        </Card>
      ))}
    </section>
  )
}

export function CostTrend(props: { trend: CostDashboard['trend'] }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const spec = useMemo<ICommonChartSpec | undefined>(() => {
    if (!props.trend.length) return
    const money = usdFormatter(locale)
    const values = props.trend
      .map((point) => ({
        month: point.month,
        estimated: Number(point.platform_cost),
        actual: point.completed_accounts ? Number(point.actual_cost) : null,
        savings: point.completed_accounts ? Number(point.savings) : null,
        completeness: completionCount(
          point.completed_accounts,
          point.total_accounts,
          locale
        ),
      }))
      .sort((a, b) => a.month.localeCompare(b.month))
    const series = [
      { id: 'estimated', name: t('Estimated price'), type: 'bar' },
      { id: 'actual', name: t('Recorded actual cost'), type: 'line' },
      { id: 'savings', name: t('Cost savings'), type: 'line' },
    ] as const
    return {
      type: 'common',
      data: [{ id: 'costs', values }],
      series: series.map((entry) => ({
        ...entry,
        dataId: 'costs',
        xField: 'month',
        yField: entry.id,
        ...(entry.type === 'bar'
          ? { barMaxWidth: 36 }
          : { invalidType: 'break' as const }),
      })),
      legends: { visible: true, orient: 'bottom' },
      axes: [
        { orient: 'bottom', type: 'band', label: { autoHide: true } },
        {
          orient: 'left',
          type: 'linear',
          label: {
            formatMethod: (value) => formatCompactNumber(Number(value), locale),
          },
        },
      ],
      tooltip: {
        activeType: 'dimension',
        dimension: {
          title: { value: (datum) => String(datum?.month ?? '') },
          content: [
            ...series.map(({ id, name }) => ({
              key: name,
              value: (datum: Record<string, unknown> | undefined) => {
                const value = datum?.[id]
                return typeof value === 'number' ? money(value) : '—'
              },
            })),
            {
              key: t('Cost entry completeness'),
              value: (datum) => String(datum?.completeness ?? ''),
            },
          ],
        },
      },
    }
  }, [locale, props.trend, t])
  return <InsightsChartCard title={t('12-month cost trend')} spec={spec} />
}
