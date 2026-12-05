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
import type {
  IBarChartSpec,
  ILineChartSpec,
  IPieChartSpec,
} from '@visactor/vchart'

import { formatCompactNumber } from '@/lib/format'

import { formatMetric } from './analytics'

type Point = { bucket: string; value: number; name?: string }
type Slice = { name: string; value: number }

export function trendSpec(
  points: Point[],
  mode: 'bar' | 'line',
  locale: string | undefined,
  options: {
    grouped?: boolean
    format?: (value: number) => string
    label: string
  }
): IBarChartSpec | ILineChartSpec | undefined {
  if (!points.length) return
  const precise =
    options.format ??
    ((value: number) => formatMetric(value, locale, { precise: true }))
  const common = {
    data: [{ id: 'trend', values: points }],
    xField: 'bucket',
    yField: 'value',
    ...(options.grouped && {
      seriesField: 'name',
      legends: { visible: true, orient: 'bottom' as const, maxRow: 2 },
    }),
    tooltip: {
      mark: {
        content: [
          {
            key: (datum: Record<string, unknown> | undefined) =>
              String(datum?.name ?? options.label),
            value: (datum: Record<string, unknown> | undefined) =>
              precise(Number(datum?.value)),
          },
        ],
      },
      dimension: {
        content: [
          {
            key: (datum: Record<string, unknown> | undefined) =>
              String(datum?.name ?? options.label),
            value: (datum: Record<string, unknown> | undefined) =>
              precise(Number(datum?.value)),
          },
        ],
      },
    },
  }
  const axes: IBarChartSpec['axes'] = [
    { orient: 'bottom', type: 'band', label: { autoHide: true } },
    {
      orient: 'left',
      type: 'linear',
      min: 0,
      label: {
        formatMethod: (value) =>
          options.format
            ? options.format(Number(value))
            : formatCompactNumber(Number(value), locale),
      },
    },
  ]
  if (mode === 'line') {
    return { ...common, axes, type: 'line', point: { style: { size: 5 } } }
  }
  return {
    ...common,
    axes,
    type: 'bar',
    stack: options.grouped,
    barMaxWidth: 44,
  }
}

export function pieSpec(
  points: Slice[],
  locale: string | undefined,
  shareLabels = false
): IPieChartSpec | undefined {
  if (!points.length) return
  const total = points.reduce((sum, point) => sum + point.value, 0)
  return {
    type: 'pie',
    data: [{ id: 'pie', values: points }],
    categoryField: 'name',
    valueField: 'value',
    seriesField: 'name',
    innerRadius: shareLabels ? 0 : 0.55,
    outerRadius: 0.75,
    legends: { visible: true, orient: 'bottom', maxRow: 2 },
    label: {
      visible: true,
      position: 'outside',
      formatMethod: (text, datum) => {
        if (!shareLabels || !datum) return String(text)
        return formatMetric(Number(datum.value) / total, locale, {
          percent: true,
        })
      },
    },
    tooltip: {
      mark: {
        content: [
          {
            key: (datum) => String(datum?.name ?? ''),
            value: (datum) => {
              const value = Number(datum?.value)
              return `${formatMetric(value, locale, { precise: true })} (${formatMetric(value / total, locale, { percent: true })})`
            },
          },
        ],
      },
    },
  }
}
