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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'

import { useInsights } from '../components/insights-context'
import { InsightsSelect } from '../components/insights-select'
import type {
  DepartmentDetails,
  DepartmentOverview,
  InsightsBootstrap,
} from '../types'
import { formatMetric } from './analytics'

function Metric(props: {
  label: string
  value: number | null | undefined
  percent?: boolean
  denominator?: number
  unit?: string
  description?: string
}) {
  const { i18n } = useTranslation()
  const { enabled } = useInsights()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const value = formatMetric(props.value, locale, {
    denominator: props.denominator,
    percent: props.percent,
  })
  const precise = formatMetric(props.value, locale, {
    denominator: props.denominator,
    percent: props.percent,
    precise: true,
  })
  const suffix = value !== '—' && props.unit ? ` ${props.unit}` : ''

  return (
    <div className='min-w-0 px-3 py-3 sm:px-4'>
      <dt className='text-muted-foreground text-xs leading-snug font-medium'>
        {props.label}
      </dt>
      <dd className='mt-1 text-lg font-semibold tabular-nums'>
        {value === '—' ? (
          value
        ) : (
          <Tooltip>
            <TooltipTrigger
              className='focus-visible:ring-ring rounded-sm text-left focus-visible:ring-2'
              aria-label={`${props.label} ${precise}${suffix}`}
            >
              {value}
              {suffix}
            </TooltipTrigger>
            {enabled && (
              <TooltipContent>
                {precise}
                {suffix}
              </TooltipContent>
            )}
          </Tooltip>
        )}
      </dd>
      {props.description && (
        <dd className='text-muted-foreground mt-0.5 text-xs'>
          {props.description}
        </dd>
      )}
    </div>
  )
}

function MetricCard(props: {
  title: string
  action?: ReactNode
  columns: string
  children: ReactNode
}) {
  return (
    <Card>
      <CardHeader className='flex flex-wrap items-center justify-between gap-2'>
        <CardTitle>
          <h2>{props.title}</h2>
        </CardTitle>
        {props.action}
      </CardHeader>
      <CardContent>
        <dl className={props.columns}>{props.children}</dl>
      </CardContent>
    </Card>
  )
}

export function DepartmentMetrics(props: {
  summary: DepartmentOverview['summary']
}) {
  const { t } = useTranslation()
  const summary = props.summary
  const columns = 'grid grid-cols-3 divide-x rounded-lg border'
  return (
    <section
      aria-label={t('Department overview')}
      className='grid gap-4 xl:grid-cols-3'
    >
      <MetricCard title={t('Members and usage')} columns={columns}>
        <Metric label={t('Total members')} value={summary.total_members} />
        <Metric label={t('Active members')} value={summary.active_members} />
        <Metric label={t('Requests')} value={summary.request_count} />
      </MetricCard>
      <MetricCard title={t('Token volume')} columns={columns}>
        <Metric label={t('Total Tokens')} value={summary.total_tokens} />
        <Metric
          label={t('Daily average tokens')}
          value={summary.daily_avg_tokens}
          denominator={summary.natural_days}
        />
        <Metric
          label={t('Daily tokens per member')}
          value={summary.daily_per_capita_tokens}
          denominator={summary.natural_days * summary.total_members}
        />
      </MetricCard>
      <MetricCard title={t('Token breakdown')} columns={columns}>
        <Metric label={t('Output Tokens')} value={summary.output_tokens} />
        <Metric
          label={t('Output token ratio')}
          percent
          value={summary.output_token_ratio}
          denominator={summary.total_tokens}
        />
        <Metric
          label={t('Cache hit rate')}
          percent
          value={summary.cache_hit_rate}
          denominator={summary.total_tokens}
        />
      </MetricCard>
    </section>
  )
}

export function DepartmentPerformance(props: {
  models: InsightsBootstrap['models']
  selected: string
  onSelect: (value: string) => void
  data?: DepartmentDetails['performance']
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const performance = props.data
  const items = [
    { value: '', label: t('All models') },
    ...props.models.map((model) => ({
      value: model.id,
      label: `${model.name} · ${model.platform}`,
    })),
  ]
  const samples = (count: number | undefined) =>
    count === undefined
      ? undefined
      : t('Samples: {{countFormatted}}', {
          countFormatted: formatMetric(count, locale, { precise: true }),
        })

  return (
    <MetricCard
      title={t('Department model performance')}
      columns='grid grid-cols-2 gap-px overflow-hidden rounded-lg border bg-border *:bg-card lg:grid-cols-4'
      action={
        <InsightsSelect
          label={t('Performance model')}
          items={items}
          value={props.selected}
          onChange={props.onSelect}
        />
      }
    >
      <Metric
        label={t('Average TPM')}
        value={performance?.tpm}
        denominator={performance?.window_minutes}
      />
      <Metric
        label={t('Average RPM')}
        value={performance?.rpm}
        denominator={performance?.window_minutes}
      />
      <Metric
        label={t('Average TTFT')}
        value={performance?.ttft_ms}
        unit='ms'
        denominator={performance?.ttft_samples}
        description={samples(performance?.ttft_samples)}
      />
      <Metric
        label={t('Estimated TPOT')}
        value={performance?.tpot_ms}
        unit='ms'
        denominator={performance?.tpot_samples}
        description={samples(performance?.tpot_samples)}
      />
    </MetricCard>
  )
}
