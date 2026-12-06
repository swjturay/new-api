import type { ISpec } from '@visactor/vchart'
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
import { lazy, Suspense, useId, type ReactNode } from 'react'

import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { cn } from '@/lib/utils'

const InsightsChart = lazy(() => import('./insights-chart'))

export function InsightsChartCard(props: {
  title: string
  help?: ReactNode
  description?: string
  action?: ReactNode
  spec?: ISpec
  children?: ReactNode
  compact?: boolean
}) {
  const id = useId()

  return (
    <Card className='min-w-0'>
      <CardHeader className='flex flex-wrap items-start justify-between gap-x-3 gap-y-1'>
        <CardTitle
          className={
            props.compact
              ? 'flex min-h-8 items-center gap-1.5 font-semibold'
              : undefined
          }
        >
          <h2 id={id}>{props.title}</h2>
          {props.help}
        </CardTitle>
        {props.action}
        {props.description && (
          <CardDescription
            className={cn('basis-full', props.compact && 'text-xs leading-5')}
          >
            {props.description}
          </CardDescription>
        )}
      </CardHeader>
      <CardContent
        className={props.compact && !props.children ? 'mt-auto' : undefined}
      >
        {props.children ??
          (props.spec ? (
            <div
              role='img'
              aria-labelledby={id}
              className={cn('min-w-0', props.compact ? 'h-[280px]' : 'h-80')}
            >
              <Suspense fallback={<LoadingState />}>
                <InsightsChart spec={props.spec} />
              </Suspense>
            </div>
          ) : (
            <EmptyState
              className={props.compact ? 'min-h-[280px]' : 'min-h-80'}
            />
          ))}
      </CardContent>
    </Card>
  )
}
