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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber } from '@/lib/format'

import { InsightsChartCard } from '../components/insights-chart-card'
import { useInsights } from '../components/insights-context'
import { InsightsHelpTip } from '../components/insights-help-tip'
import { InsightsSelect } from '../components/insights-select'
import type { DepartmentDetails } from '../types'
import {
  ALL_MONTHS,
  CNY_PER_USD,
  formatCnyCostAxis,
  formatCostAmount,
  formatMetric,
  formatMonthLabel,
  heavyUsersForMonth,
  modelFamilyTotals,
  monthKey,
  monthlyActualCosts,
} from './analytics'
import { pieSpec, trendSpec } from './chart-specs'

function MonthSelect(props: {
  label: string
  months: string[]
  value: string
  onChange: (value: string) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const items = [
    { value: ALL_MONTHS, label: t('All months') },
    ...props.months.map((month) => ({
      value: month,
      label: formatMonthLabel(month, locale),
    })),
  ]
  return (
    <InsightsSelect
      hideLabel
      label={props.label}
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
  const { enabled } = useInsights()
  const users = useMemo(
    () => heavyUsersForMonth(props.details, month),
    [props.details, month]
  )
  const maximum = users[0]?.tokens || 1

  return (
    <InsightsChartCard
      compact
      className='xl:min-h-[340px]'
      title={t('Top 10 users by tokens')}
      help={
        <InsightsHelpTip label={t('About heavy users')}>
          {t(
            'Users ranked by total tokens across all months or for the selected month.'
          )}
        </InsightsHelpTip>
      }
      action={
        <MonthSelect
          label={t('Heavy user month')}
          months={months}
          value={month}
          onChange={setMonth}
        />
      }
    >
      {users.length ? (
        <ol
          role='list'
          aria-label={t('Top 10 users by tokens')}
          className='grid list-none gap-1'
        >
          {users.map((user) => {
            const department = user.department || t('Unassigned')
            return (
              <li key={user.id}>
                <Tooltip>
                  <TooltipTrigger
                    type='button'
                    className='focus-visible:ring-ring grid w-full grid-cols-[4.5rem_minmax(0,1fr)] items-center gap-2 rounded-md focus-visible:ring-2'
                    aria-label={`${user.name} · ${department} · ${t('Total Tokens')}: ${formatMetric(user.tokens, locale, { precise: true })}`}
                  >
                    <span className='truncate text-right text-sm font-medium'>
                      {user.name}
                    </span>
                    <span className='relative h-5 overflow-hidden rounded-md bg-[var(--ins-surface-muted)]'>
                      <span
                        className='absolute inset-y-0 left-0 rounded-md bg-[color-mix(in_srgb,var(--ins-primary)_26%,transparent)]'
                        style={{
                          width: `${Math.max(2, (user.tokens / maximum) * 100)}%`,
                        }}
                        aria-hidden='true'
                      />
                      <span className='relative flex h-full items-center justify-end pr-2 text-sm tabular-nums'>
                        {formatCompactNumber(user.tokens, locale)}
                      </span>
                    </span>
                  </TooltipTrigger>
                  {enabled && (
                    <TooltipContent>
                      {user.name} · {department} ·{' '}
                      {formatMetric(user.tokens, locale, { precise: true })}{' '}
                      {t('Total Tokens')}
                    </TooltipContent>
                  )}
                </Tooltip>
              </li>
            )
          })}
        </ol>
      ) : undefined}
    </InsightsChartCard>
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
        formatBucket: (bucket) => formatMonthLabel(bucket, locale),
        label: t('Total Tokens'),
      })
    }
    const points =
      month === ALL_MONTHS
        ? all
        : monthly.filter((point) => point.bucket === month)
    return pieSpec(points.map(localize), locale, (value, total) =>
      new Intl.NumberFormat(locale, {
        style: 'percent',
        maximumFractionDigits: 1,
      }).format(value / total)
    )
  }, [all, locale, mode, month, monthly, t])

  return (
    <InsightsChartCard
      compact
      title={t('Model usage share')}
      help={
        <InsightsHelpTip label={t('About model usage share')}>
          {t('Token consumption by model family')}
        </InsightsHelpTip>
      }
      spec={spec}
      action={
        <div className='flex flex-wrap items-center gap-2'>
          {mode === 'pie' && (
            <MonthSelect
              label={t('Model usage month')}
              months={months}
              value={month}
              onChange={setMonth}
            />
          )}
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
            <ToggleGroupItem value='bar'>{t('Bar chart')}</ToggleGroupItem>
          </ToggleGroup>
        </div>
      }
    />
  )
}

export function MonthlyActualCostChart(props: {
  series: DepartmentDetails['monthly_actual_cost']
  currentMonth: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [currency, setCurrency] = useState<'USD' | 'CNY'>('CNY')
  const { spec, total } = useMemo(() => {
    const { points, total } = monthlyActualCosts(
      props.series,
      props.currentMonth
    )
    return {
      total,
      spec: trendSpec(points, 'bar', locale, {
        label: t('Actual cost'),
        color: ['#d69b36'],
        formatBucket: (bucket) => formatMonthLabel(bucket, locale),
        formatValue: (value) => formatCostAmount(value, currency, locale),
        formatLabel: (value) => formatCostAmount(value, currency, locale, true),
        formatAxis:
          currency === 'CNY'
            ? (value) => formatCnyCostAxis(value, locale)
            : undefined,
      }),
    }
  }, [currency, locale, props.currentMonth, props.series, t])

  return (
    <InsightsChartCard
      compact
      className='xl:min-h-[340px]'
      chartHeightClassName='h-[260px]'
      title={t('Monthly actual cost')}
      description={t(
        'Covers managed platform accounts only. Costs are estimated from AI subscription prices.'
      )}
      spec={spec}
      action={
        <div className='ms-auto flex flex-wrap items-center justify-end gap-2'>
          <div className='flex items-baseline gap-1.5 whitespace-nowrap'>
            <span className='text-muted-foreground text-xs'>
              {t('Cumulative cost')}
            </span>
            <strong className='text-lg font-semibold tabular-nums'>
              {spec ? formatCostAmount(total, currency, locale) : '—'}
            </strong>
          </div>
          <InsightsHelpTip label={t('About the cost exchange rate')}>
            {t('Fixed conversion: 1 USD = {{rate}} CNY', {
              rate: String(CNY_PER_USD),
            })}
          </InsightsHelpTip>
          <ToggleGroup
            variant='outline'
            size='sm'
            value={[currency]}
            aria-label={t('Cost currency')}
            onValueChange={([next]) => {
              if (next === 'USD' || next === 'CNY') setCurrency(next)
            }}
          >
            <ToggleGroupItem value='CNY'>{t('Chinese yuan')}</ToggleGroupItem>
            <ToggleGroupItem value='USD'>{t('US dollar')}</ToggleGroupItem>
          </ToggleGroup>
        </div>
      }
    />
  )
}
