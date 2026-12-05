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
import { useThemeColor } from '@/lib/theme-color'
import { VCHART_OPTION } from '@/lib/vchart'

export default function InsightsChart(props: { spec: ISpec }) {
  const { resolvedTheme } = useTheme()
  const accent = useThemeColor('--chart-1')
  const theme = resolvedTheme === 'dark' ? 'dark' : 'light'
  const option = useMemo(() => ({ ...VCHART_OPTION, theme }), [theme])
  const spec = useMemo<ISpec>(
    () => ({
      animation: false,
      background: 'transparent',
      ...props.spec,
      tooltip: { ...props.spec.tooltip, renderMode: 'canvas' },
      ...(accent &&
        props.spec.type !== 'common' &&
        !props.spec.color &&
        !('seriesField' in props.spec) && { color: [accent] }),
    }),
    [accent, props.spec]
  )
  return <VChart spec={spec} option={option} />
}
