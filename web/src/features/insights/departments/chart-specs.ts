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
  IAreaChartSpec,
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
  mode: 'bar' | 'line' | 'area',
  locale: string | undefined,
  options: {
    grouped?: boolean
    color?: string[]
    formatValue?: (value: number) => string
    formatLabel?: (value: number) => string
    formatAxis?: (value: number) => string
    formatBucket?: (bucket: string) => string
    label: string
  }
): IBarChartSpec | ILineChartSpec | IAreaChartSpec | undefined {
  if (!points.length) return
  const precise =
    options.formatValue ??
    ((value: number) => formatMetric(value, locale, { precise: true }))
  const compact =
    options.formatLabel ??
    ((value: number) => formatCompactNumber(value, locale))
  const content = [
    {
      key: (datum: Record<string, unknown> | undefined) =>
        String(datum?.name ?? options.label),
      value: (datum: Record<string, unknown> | undefined) =>
        precise(Number(datum?.value)),
    },
  ]
  const title = options.formatBucket && {
    value: (datum: Record<string, unknown> | undefined) =>
      options.formatBucket?.(String(datum?.bucket ?? '')) ?? '',
  }
  const common = {
    data: [{ id: 'trend', values: points }],
    xField: 'bucket',
    yField: 'value',
    padding: { top: 26, right: 18, bottom: 6, left: 6 },
    ...(options.color ? { color: options.color } : {}),
    ...(options.grouped && {
      seriesField: 'name',
      legends: {
        visible: true,
        orient: 'bottom' as const,
        maxRow: 2,
        item: { label: { style: { fontSize: 14 } } },
      },
    }),
    tooltip: {
      mark: { title, content },
      dimension: { title, content },
    },
  }
  const axes: IBarChartSpec['axes'] = [
    {
      orient: 'bottom',
      type: 'band',
      tick: { visible: false },
      label: {
        autoHide: true,
        space: 10,
        style: { fontSize: 14 },
        formatMethod: options.formatBucket
          ? (value) => options.formatBucket?.(String(value)) ?? ''
          : undefined,
      },
    },
    {
      orient: 'left',
      type: 'linear',
      min: 0,
      expand: { max: 0.15 },
      domainLine: { visible: false },
      tick: { visible: false },
      label: {
        space: 10,
        style: { fontSize: 14 },
        formatMethod: (value) => (options.formatAxis ?? compact)(Number(value)),
      },
    },
  ]
  const label = {
    visible: !options.grouped,
    position: 'top' as const,
    offset: 6,
    style: { fontSize: 14 },
    formatMethod: (_text: string | string[], datum?: Record<string, unknown>) =>
      compact(Number(datum?.value)),
  }
  const point = { visible: true, style: { size: 7 } }
  if (mode === 'area') {
    return {
      ...common,
      axes,
      type: 'area',
      label,
      point,
      line: { style: { curveType: 'monotone', lineWidth: 2.5 } },
      area: { style: { fillOpacity: 0.12 } },
    }
  }
  if (mode === 'line') {
    return {
      ...common,
      axes,
      type: 'line',
      point,
      line: { style: { curveType: 'monotone', lineWidth: 2.5 } },
      label,
    }
  }
  return {
    ...common,
    axes,
    type: 'bar',
    stack: options.grouped,
    barMaxWidth: 44,
    bar: { style: { cornerRadius: [5, 5, 1, 1] } },
    label,
  }
}

export function pieSpec(
  points: Slice[],
  locale: string | undefined,
  formatLabel: (value: number, total: number) => string,
  formatValue = (value: number) =>
    formatMetric(value, locale, { precise: true })
): IPieChartSpec | undefined {
  if (!points.length) return
  const total = points.reduce((sum, point) => sum + point.value, 0)
  const sliceLabels = new Map(
    points.map(({ name, value }) => [name, formatLabel(value, total)])
  )
  return {
    type: 'pie',
    data: [{ id: 'pie', values: points }],
    categoryField: 'name',
    valueField: 'value',
    seriesField: 'name',
    innerRadius: 0.45,
    outerRadius: 0.72,
    pie: {
      style: {
        cornerRadius: 4,
      },
    },
    legends: {
      visible: true,
      orient: 'bottom',
      maxRow: 2,
      autoPage: true,
      pager: { type: 'scrollbar', x: 0, y: 0, width: 0, height: 6 },
      item: {
        label: {
          style: { fontSize: 14 },
          formatMethod: (name) => {
            const value = sliceLabels.get(String(name))
            return value === undefined ? String(name) : `${name} · ${value}`
          },
        },
      },
    },
    label: {
      visible: true,
      position: 'outside',
      line: { visible: true },
      style: { fontSize: 14, lineHeight: 18 },
      formatMethod: (_text, datum) =>
        datum
          ? [String(datum.name), formatLabel(Number(datum.value), total)]
          : '',
    },
    tooltip: {
      mark: {
        content: [
          {
            key: (datum) => String(datum?.name ?? ''),
            value: (datum) => {
              const value = Number(datum?.value)
              return `${formatValue(value)} (${formatMetric(value / total, locale, { percent: true })})`
            },
          },
        ],
      },
    },
  }
}
