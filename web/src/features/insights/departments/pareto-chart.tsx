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
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber } from '@/lib/format'

import { InsightsChartCard } from '../components/insights-chart-card'
import type { DepartmentDetails } from '../types'
import { formatMetric, UNASSIGNED } from './analytics'

export function ParetoChart(props: { details: DepartmentDetails }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [mode, setMode] = useState<'department' | 'member'>('department')
  const spec = useMemo<ICommonChartSpec | undefined>(() => {
    const input =
      mode === 'department'
        ? props.details.department_pareto
        : props.details.member_pareto
    const rows = [...input]
      .sort((a, b) => b.tokens - a.tokens)
      .map((entry, index) => ({
        ...entry,
        label: entry.id === UNASSIGNED ? t('Unassigned') : entry.name,
        rank: String(index + 1),
      }))
    if (!rows.length) return

    const percent = (value: unknown) =>
      formatMetric(Number(value), locale, { percent: true })
    const tokens = t('Total Tokens')
    const cumulative = t('Cumulative share')
    return {
      type: 'common',
      data: [{ id: 'pareto', values: rows }],
      legends: { visible: true, orient: 'bottom' },
      series: [
        {
          type: 'bar',
          id: 'tokens',
          name: tokens,
          dataId: 'pareto',
          xField: 'rank',
          yField: 'tokens',
          barMaxWidth: 44,
        },
        {
          type: 'line',
          id: 'cumulative',
          name: cumulative,
          dataId: 'pareto',
          xField: 'rank',
          yField: 'cumulative_ratio',
          point: { style: { size: 4 } },
        },
      ],
      axes: [
        {
          orient: 'bottom',
          type: 'band',
          label: {
            autoHide: true,
            formatMethod: (value) =>
              rows[Number(value) - 1]?.label ?? String(value),
          },
        },
        {
          orient: 'left',
          type: 'linear',
          seriesId: 'tokens',
          min: 0,
          label: {
            formatMethod: (value) => formatCompactNumber(Number(value), locale),
          },
        },
        {
          orient: 'right',
          type: 'linear',
          seriesId: 'cumulative',
          min: 0,
          max: 1,
          grid: { visible: false },
          label: { formatMethod: percent },
        },
      ],
      markLine: {
        y: 0.8,
        relativeSeriesId: 'cumulative',
        line: { style: { lineDash: [5, 4] } },
        startSymbol: { visible: false },
        endSymbol: { visible: false },
        label: { text: percent(0.8) },
      },
      tooltip: {
        activeType: 'dimension',
        dimension: {
          title: { value: (datum) => String(datum?.label ?? '') },
          content: [
            {
              key: tokens,
              value: (datum) =>
                formatMetric(Number(datum?.tokens), locale, { precise: true }),
            },
            { key: t('Token share'), value: (datum) => percent(datum?.ratio) },
            {
              key: cumulative,
              value: (datum) => percent(datum?.cumulative_ratio),
            },
          ],
        },
      },
    }
  }, [
    locale,
    mode,
    props.details.department_pareto,
    props.details.member_pareto,
    t,
  ])

  return (
    <InsightsChartCard
      title={t('Pareto analysis')}
      description={t('Tokens and cumulative share')}
      spec={spec}
      action={
        <ToggleGroup
          variant='outline'
          size='sm'
          value={[mode]}
          aria-label={t('Pareto breakdown')}
          onValueChange={([next]) => {
            if (next === 'department' || next === 'member') setMode(next)
          }}
        >
          <ToggleGroupItem value='department'>
            {t('Departments')}
          </ToggleGroupItem>
          <ToggleGroupItem value='member'>{t('Members')}</ToggleGroupItem>
        </ToggleGroup>
      }
    />
  )
}
