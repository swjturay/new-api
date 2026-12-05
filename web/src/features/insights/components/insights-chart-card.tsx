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

const InsightsChart = lazy(() => import('./insights-chart'))

export function InsightsChartCard(props: {
  title: string
  description?: string
  action?: ReactNode
  spec?: ISpec
}) {
  const id = useId()

  return (
    <Card className='min-w-0'>
      <CardHeader className='flex flex-wrap items-start justify-between gap-3'>
        <div className='space-y-1'>
          <CardTitle>
            <h2 id={id}>{props.title}</h2>
          </CardTitle>
          {props.description && (
            <CardDescription>{props.description}</CardDescription>
          )}
        </div>
        {props.action}
      </CardHeader>
      <CardContent>
        {props.spec ? (
          <div role='img' aria-labelledby={id} className='h-80 min-w-0'>
            <Suspense fallback={<LoadingState />}>
              <InsightsChart spec={props.spec} />
            </Suspense>
          </div>
        ) : (
          <EmptyState className='min-h-80' />
        )}
      </CardContent>
    </Card>
  )
}
