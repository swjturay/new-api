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
import { Gauge } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'

import { useInsights } from '../components/insights-context'
import { InsightsHelpTip } from '../components/insights-help-tip'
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
    <div className='insights-metric-card min-w-0'>
      <dt className='insights-metric-card__label'>{props.label}</dt>
      <dd className='insights-metric-card__value'>
        {value === '—' ? (
          value
        ) : (
          <Tooltip>
            <TooltipTrigger
              className='focus-visible:ring-ring rounded-sm text-left focus-visible:ring-2'
              aria-label={`${props.label} ${precise}${suffix}`}
            >
              {value}
              {value !== '—' && props.unit && (
                <span className='insights-metric-card__unit'>{props.unit}</span>
              )}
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
        <dd className='insights-metric-card__detail'>{props.description}</dd>
      )}
    </div>
  )
}

function MetricGroup(props: {
  title: string
  primary: ReactNode
  children: ReactNode
}) {
  return (
    <div className='insights-dept-group flex min-w-0 flex-col'>
      <h3 className='text-muted-foreground m-0 px-4 pt-3 text-xs font-medium'>
        {props.title}
      </h3>
      <dl className='mt-auto'>
        <div className='insights-dept-lead'>{props.primary}</div>
        <div className='insights-dept-sub grid grid-cols-2 divide-x divide-[var(--ins-border)] border-t border-[var(--ins-border)]'>
          {props.children}
        </div>
      </dl>
    </div>
  )
}

export function DepartmentMetrics(props: {
  summary: DepartmentOverview['summary']
}) {
  const { t } = useTranslation()
  const summary = props.summary
  return (
    <section aria-label={t('Department overview')}>
      <h2 className='sr-only'>{t('Department overview')}</h2>
      <div className='insights-panel insights-panel--flush grid md:grid-cols-3'>
        <MetricGroup
          title={t('Members and usage')}
          primary={
            <Metric label={t('Total members')} value={summary.total_members} />
          }
        >
          <Metric label={t('Active members')} value={summary.active_members} />
          <Metric label={t('Request count')} value={summary.request_count} />
        </MetricGroup>
        <MetricGroup
          title={t('Token volume')}
          primary={
            <Metric
              label={t('Total token count')}
              value={summary.total_tokens}
            />
          }
        >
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
        </MetricGroup>
        <MetricGroup
          title={t('Token breakdown')}
          primary={
            <Metric
              label={t('Output token count')}
              value={summary.output_tokens}
            />
          }
        >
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
        </MetricGroup>
      </div>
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
    <section className='insights-panel'>
      <div className='flex flex-wrap items-center justify-between gap-4'>
        <div className='flex min-w-0 items-center gap-3'>
          <span className='insights-section-icon insights-section-icon--primary'>
            <Gauge aria-hidden='true' />
          </span>
          <h2 className='m-0 flex items-center gap-1.5 text-base font-semibold'>
            {t('Department model performance')}
            <InsightsHelpTip label={t('About department model performance')}>
              {t(
                'Aggregates valid samples in the selected date and department range.'
              )}
            </InsightsHelpTip>
          </h2>
        </div>
        <InsightsSelect
          label={t('Performance model')}
          items={items}
          value={props.selected}
          onChange={props.onSelect}
        />
      </div>
      <dl className='mt-4 grid grid-cols-2 gap-px overflow-hidden rounded-[10px] border border-[var(--ins-border)] bg-[var(--ins-border)] lg:grid-cols-4'>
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
          label={t('Mean TTFT')}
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
      </dl>
    </section>
  )
}
