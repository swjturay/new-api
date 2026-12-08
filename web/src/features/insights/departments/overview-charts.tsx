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
import { toIntlLocale } from '@/i18n/languages'

import { InsightsChartCard } from '../components/insights-chart-card'
import { InsightsHelpTip } from '../components/insights-help-tip'
import type { DepartmentOverview, Granularity } from '../types'
import { formatMetric, formatMonthLabel, groupDepartments } from './analytics'
import { pieSpec, trendSpec } from './chart-specs'

export function AudienceCharts(props: { overview: DepartmentOverview }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const growth = useMemo(() => {
    const countLabel = (count: number) =>
      t('{{countFormatted}} people', {
        countFormatted: formatMetric(count, locale, { precise: true }),
      })
    return trendSpec(
      props.overview.user_growth.map((point) => ({
        bucket: point.bucket,
        value: point.users,
      })),
      'area',
      locale,
      {
        label: t('User count'),
        formatBucket: (bucket) => formatMonthLabel(bucket, locale),
        formatValue: countLabel,
        formatLabel: (count) => formatMetric(count, locale, { precise: true }),
        formatAxis: countLabel,
      }
    )
  }, [props.overview.user_growth, locale, t])
  const distribution = useMemo(() => {
    const departments = groupDepartments(
      props.overview.member_distribution,
      (count) =>
        t('Other {{countFormatted}} departments', {
          countFormatted: formatMetric(count, locale, { precise: true }),
        })
    )
    const countLabel = (count: number) => {
      const countFormatted = formatMetric(count, locale, { precise: true })
      return locale?.startsWith('zh')
        ? t('{{countFormatted}} people', { countFormatted })
        : countFormatted
    }
    return pieSpec(departments, locale, countLabel, countLabel)
  }, [props.overview.member_distribution, locale, t])

  return (
    <div className='grid items-stretch gap-[18px] xl:grid-cols-2'>
      <InsightsChartCard
        compact
        title={t('User count')}
        help={
          <InsightsHelpTip label={t('About user growth')}>
            {t('Cumulative platform users at month end')}
          </InsightsHelpTip>
        }
        spec={growth}
      />
      <InsightsChartCard
        compact
        title={t('Users by department')}
        help={
          <InsightsHelpTip label={t('About user department distribution')}>
            {t(
              'Site-wide distribution of current users. Department and model filters do not apply.'
            )}
          </InsightsHelpTip>
        }
        spec={distribution}
      />
    </div>
  )
}

export function DepartmentTokenTrend(props: {
  overview: DepartmentOverview
  granularity: Granularity
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [mode, setMode] = useState<'bar' | 'line'>('bar')
  const spec = useMemo(() => {
    const points = props.overview.series.map((point) => ({
      bucket: point.bucket.slice(0, 10),
      value: point.total_tokens,
    }))
    return trendSpec(points, mode, locale, {
      label: t('Total Tokens'),
      formatBucket:
        props.granularity === 'month'
          ? (bucket) => formatMonthLabel(bucket, locale)
          : undefined,
    })
  }, [props.overview.series, props.granularity, mode, locale, t])

  return (
    <InsightsChartCard
      compact
      title={t('R&D token consumption')}
      help={
        <InsightsHelpTip label={t('About department token consumption')}>
          {t(
            'Total tokens across the selected departments in each time bucket.'
          )}
        </InsightsHelpTip>
      }
      spec={spec}
      action={
        <ToggleGroup
          variant='outline'
          size='sm'
          value={[mode]}
          aria-label={t('Token trend chart type')}
          onValueChange={([next]) => {
            if (next === 'bar' || next === 'line') setMode(next)
          }}
        >
          <ToggleGroupItem value='bar'>{t('Bar chart')}</ToggleGroupItem>
          <ToggleGroupItem value='line'>{t('Line chart')}</ToggleGroupItem>
        </ToggleGroup>
      }
    />
  )
}
