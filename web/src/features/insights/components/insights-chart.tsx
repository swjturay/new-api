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
import { VChart } from '@visactor/react-vchart'
import type { ISpec } from '@visactor/vchart'
import { useMemo } from 'react'

import { useTheme } from '@/context/theme-provider'
import { VCHART_OPTION } from '@/lib/vchart'

import { INSIGHTS_FONT_FAMILY, INSIGHTS_PALETTE } from './insights-chart-theme'

export default function InsightsChart(props: { spec: ISpec }) {
  const { resolvedTheme } = useTheme()
  const isDark = resolvedTheme === 'dark'
  const theme = isDark ? 'dark' : 'light'
  const option = useMemo(() => ({ ...VCHART_OPTION, theme }), [theme])
  const spec = useMemo<ISpec>(() => {
    const surface = isDark ? '#171a21' : '#ffffff'
    const border = isDark ? '#303641' : '#e1e4e9'
    const ink = isDark ? '#f4f4f5' : '#18181b'
    const muted = isDark ? '#a8b0bd' : '#626b7a'
    const hasCustomColor = Boolean(props.spec.color)
    const isMultiSeries =
      props.spec.type === 'pie' ||
      props.spec.type === 'common' ||
      'seriesField' in props.spec
    let defaultColors: string[] | undefined
    if (!hasCustomColor) {
      defaultColors = isMultiSeries
        ? [...INSIGHTS_PALETTE]
        : [INSIGHTS_PALETTE[0]]
    }

    return {
      animation: false,
      background: 'transparent',
      ...props.spec,
      ...(defaultColors ? { color: defaultColors } : {}),
      theme: {
        fontFamily: INSIGHTS_FONT_FAMILY,
        component: {
          axis: {
            label: { style: { fill: muted, fontSize: 14 } },
            domainLine: { style: { stroke: border } },
            grid: { style: { stroke: border, lineDash: [] } },
          },
          legend: {
            item: {
              label: { style: { fill: muted, fontSize: 14 } },
            },
          },
          tooltip: {
            panel: {
              backgroundColor: surface,
              border: { color: border, width: 1, radius: 10 },
            },
            titleLabel: { fontColor: ink, fontSize: 14 },
            keyLabel: { fontColor: muted, fontSize: 14 },
            valueLabel: { fontColor: ink, fontSize: 14 },
          },
        },
      },
      tooltip: { ...props.spec.tooltip, renderMode: 'canvas' },
    }
  }, [isDark, props.spec])
  return <VChart spec={spec} option={option} />
}
