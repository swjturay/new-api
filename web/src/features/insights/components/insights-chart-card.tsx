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
import type { ISpec } from '@visactor/vchart'
import { lazy, Suspense, useId, type ReactNode } from 'react'

import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import { cn } from '@/lib/utils'

const InsightsChart = lazy(() => import('./insights-chart'))

export function InsightsChartCard(props: {
  title: string
  help?: ReactNode
  icon?: ReactNode
  iconTone?: 'primary' | 'secondary'
  description?: string
  action?: ReactNode
  spec?: ISpec
  children?: ReactNode
  compact?: boolean
  chartHeightClassName?: string
  className?: string
}) {
  const id = useId()
  const heightClass =
    props.chartHeightClassName ?? (props.compact ? 'h-[280px]' : 'h-[320px]')

  return (
    <section
      data-slot='card'
      className={cn(
        'insights-panel flex min-w-0 flex-col',
        props.className
      )}
    >
      <div className='flex flex-wrap items-start justify-between gap-x-3 gap-y-2'>
        <div className='flex min-w-0 items-start gap-3'>
          {props.icon && (
            <span
              className={cn(
                'insights-section-icon',
                props.iconTone === 'primary'
                  ? 'insights-section-icon--primary'
                  : 'insights-section-icon--secondary'
              )}
            >
              {props.icon}
            </span>
          )}
          <div className='min-w-0'>
            <div className='flex min-h-7 items-center gap-1.5'>
              <h2
                id={id}
                className='m-0 text-base font-semibold tracking-normal'
              >
                {props.title}
              </h2>
              {props.help}
            </div>
            {props.description && (
              <p className='text-muted-foreground m-0 mt-0.5 text-xs leading-5'>
                {props.description}
              </p>
            )}
          </div>
        </div>
        {props.action}
      </div>
      <div
        className={cn(
          'mt-3 min-w-0',
          props.compact && !props.children && 'mt-auto pt-2'
        )}
      >
        {props.children ??
          (props.spec ? (
            <div
              role='img'
              aria-labelledby={id}
              className={cn('min-w-0', heightClass)}
            >
              <Suspense fallback={<LoadingState />}>
                <InsightsChart spec={props.spec} />
              </Suspense>
            </div>
          ) : (
            <EmptyState
              className={props.compact ? 'min-h-[260px]' : 'min-h-80'}
            />
          ))}
      </div>
    </section>
  )
}
