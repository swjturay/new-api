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
import type { DepartmentOverview, Granularity } from '../types'
import { groupDepartments, monthKey, UNASSIGNED } from './analytics'
import { pieSpec, trendSpec } from './chart-specs'

export function AudienceCharts(props: { overview: DepartmentOverview }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const growth = useMemo(
    () =>
      trendSpec(
        props.overview.user_growth.map((point) => ({
          bucket: monthKey(point.bucket),
          value: point.users,
        })),
        'line',
        locale,
        { label: t('Users') }
      ),
    [props.overview.user_growth, locale, t]
  )
  const distribution = useMemo(
    () =>
      pieSpec(
        groupDepartments(props.overview.member_distribution, t('Other')).map(
          (department) => ({
            name:
              department.id === UNASSIGNED ? t('Unassigned') : department.name,
            value: department.value,
          })
        ),
        locale
      ),
    [props.overview.member_distribution, locale, t]
  )

  return (
    <div className='grid gap-4 lg:grid-cols-2'>
      <InsightsChartCard
        title={t('Users')}
        description={t('Cumulative platform users at month end')}
        spec={growth}
      />
      <InsightsChartCard
        title={t('Users by department')}
        description={t('Site-wide distribution · Top 7 departments')}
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
    const points = props.overview.series.flatMap((point) => {
      const bucket =
        props.granularity === 'month'
          ? monthKey(point.bucket)
          : point.bucket.slice(0, 10)
      if (!point.departments.length) {
        return [{ bucket, name: t('Total Tokens'), value: point.total_tokens }]
      }
      return point.departments.map((department) => ({
        bucket,
        name: department.id === UNASSIGNED ? t('Unassigned') : department.name,
        value: department.total_tokens,
      }))
    })
    return trendSpec(points, mode, locale, {
      grouped: true,
      label: t('Total Tokens'),
    })
  }, [props.overview.series, props.granularity, mode, locale, t])

  return (
    <InsightsChartCard
      title={t('R&D token consumption')}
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
          <ToggleGroupItem value='bar'>{t('Stacked bars')}</ToggleGroupItem>
          <ToggleGroupItem value='line'>{t('Line chart')}</ToggleGroupItem>
        </ToggleGroup>
      }
    />
  )
}
