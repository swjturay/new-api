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
import type { IBarChartSpec } from '@visactor/vchart'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber } from '@/lib/format'

import { InsightsChartCard } from '../components/insights-chart-card'
import { InsightsSelect } from '../components/insights-select'
import type { DepartmentDetails } from '../types'
import {
  ALL_MONTHS,
  formatMetric,
  heavyUsersForMonth,
  modelFamilyTotals,
  monthKey,
  monthlyActualCosts,
} from './analytics'
import { pieSpec, trendSpec } from './chart-specs'

function MonthSelect(props: {
  months: string[]
  value: string
  onChange: (value: string) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formatter = new Intl.DateTimeFormat(locale, {
    month: 'long',
    year: 'numeric',
    timeZone: 'UTC',
  })
  const items = [
    { value: ALL_MONTHS, label: t('All months') },
    ...props.months.map((month) => ({
      value: month,
      label: formatter.format(new Date(`${month}-01T00:00:00Z`)),
    })),
  ]
  return (
    <InsightsSelect
      label={t('Reporting month')}
      items={items}
      value={props.value}
      onChange={props.onChange}
    />
  )
}

export function HeavyUsersChart(props: { details: DepartmentDetails }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [selected, setMonth] = useState(ALL_MONTHS)
  const months = useMemo(
    () =>
      [
        ...new Set(
          props.details.monthly_members.map((point) => monthKey(point.bucket))
        ),
      ]
        .sort()
        .reverse(),
    [props.details.monthly_members]
  )
  const month = months.includes(selected) ? selected : ALL_MONTHS
  const spec = useMemo<IBarChartSpec | undefined>(() => {
    const rows = heavyUsersForMonth(props.details, month)
      .map((row, index) => ({ ...row, rank: String(index + 1) }))
      .reverse()
    if (!rows.length) return
    return {
      type: 'bar',
      data: [{ id: 'members', values: rows }],
      direction: 'horizontal',
      xField: 'tokens',
      yField: 'rank',
      barMaxWidth: 20,
      axes: [
        {
          orient: 'bottom',
          type: 'linear',
          min: 0,
          label: {
            formatMethod: (value) => formatCompactNumber(Number(value), locale),
          },
        },
        {
          orient: 'left',
          type: 'band',
          label: {
            formatMethod: (value) => {
              const row = rows[rows.length - Number(value)]
              return row ? `${row.rank}. ${row.name}` : String(value)
            },
            style: { maxLineWidth: 125 },
          },
        },
      ],
      tooltip: {
        activeType: 'mark',
        mark: {
          title: { value: (datum) => String(datum?.name ?? '') },
          content: [
            {
              key: t('Department'),
              value: (datum) => String(datum?.department || t('Unassigned')),
            },
            {
              key: t('Total Tokens'),
              value: (datum) =>
                formatMetric(Number(datum?.tokens), locale, { precise: true }),
            },
          ],
        },
      },
    }
  }, [locale, month, props.details, t])

  return (
    <InsightsChartCard
      title={t('Top 10 users by tokens')}
      spec={spec}
      action={<MonthSelect months={months} value={month} onChange={setMonth} />}
    />
  )
}

export function ModelFamilyChart(props: {
  series: DepartmentDetails['model_series']
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [mode, setMode] = useState<'pie' | 'bar'>('pie')
  const [selected, setMonth] = useState(ALL_MONTHS)
  const monthly = useMemo(
    () => modelFamilyTotals(props.series, true),
    [props.series]
  )
  const all = useMemo(
    () => modelFamilyTotals(props.series, false),
    [props.series]
  )
  const months = useMemo(
    () =>
      [...new Set(props.series.map((point) => monthKey(point.bucket)))]
        .sort()
        .reverse(),
    [props.series]
  )
  const month = months.includes(selected) ? selected : ALL_MONTHS
  const spec = useMemo(() => {
    const localize = (point: (typeof all)[number]) => ({
      ...point,
      name: point.name === 'Other' ? t('Other') : point.name,
    })
    if (mode === 'bar') {
      return trendSpec(monthly.map(localize), 'bar', locale, {
        grouped: true,
        label: t('Total Tokens'),
      })
    }
    const points =
      month === ALL_MONTHS
        ? all
        : monthly.filter((point) => point.bucket === month)
    return pieSpec(points.map(localize), locale, true)
  }, [all, locale, mode, month, monthly, t])

  return (
    <InsightsChartCard
      title={t('Model usage share')}
      description={t('Token consumption by model family')}
      spec={spec}
      action={
        <div className='flex flex-wrap items-center gap-2'>
          <ToggleGroup
            variant='outline'
            size='sm'
            value={[mode]}
            aria-label={t('Model usage chart type')}
            onValueChange={([next]) => {
              if (next === 'pie' || next === 'bar') setMode(next)
            }}
          >
            <ToggleGroupItem value='pie'>{t('Pie chart')}</ToggleGroupItem>
            <ToggleGroupItem value='bar'>
              {t('Monthly stacked bars')}
            </ToggleGroupItem>
          </ToggleGroup>
          {mode === 'pie' && (
            <MonthSelect months={months} value={month} onChange={setMonth} />
          )}
        </div>
      }
    />
  )
}

// The Insights reference uses a fixed display rate for historical cost comparisons.
const CNY_PER_USD = 6.7

export function MonthlyActualCostChart(props: {
  series: DepartmentDetails['monthly_actual_cost']
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [currency, setCurrency] = useState<'USD' | 'CNY'>('USD')
  const { spec, description } = useMemo(() => {
    const { points, total } = monthlyActualCosts(props.series)
    if (points.length === 0) return {}

    // The shared billing formatters follow the system currency. This chart has an explicit currency selector.
    const formatter = new Intl.NumberFormat(locale, {
      style: 'currency',
      currency,
    })
    const rate = currency === 'CNY' ? CNY_PER_USD : 1
    const totalCost = `${t('Total')} ${formatter.format(total * rate)}`
    const conversion = t('Fixed conversion: 1 USD = {{rate}} CNY', {
      rate: formatMetric(CNY_PER_USD, locale),
    })

    return {
      spec: trendSpec(
        points.map((point) => ({ ...point, value: point.value * rate })),
        'bar',
        locale,
        { format: (value) => formatter.format(value), label: t('Actual cost') }
      ),
      description:
        currency === 'CNY' ? `${totalCost} · ${conversion}` : totalCost,
    }
  }, [currency, locale, props.series, t])
  if (!props.series.length) return null

  return (
    <InsightsChartCard
      title={t('Monthly actual cost')}
      spec={spec}
      description={description}
      action={
        spec && (
          <ToggleGroup
            variant='outline'
            size='sm'
            value={[currency]}
            aria-label={t('Cost currency')}
            onValueChange={([next]) => {
              if (next === 'USD' || next === 'CNY') setCurrency(next)
            }}
          >
            <ToggleGroupItem value='USD'>USD</ToggleGroupItem>
            <ToggleGroupItem value='CNY'>CNY</ToggleGroupItem>
          </ToggleGroup>
        )
      }
    />
  )
}
