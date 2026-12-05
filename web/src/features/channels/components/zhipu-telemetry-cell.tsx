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
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import {
  formatNumber,
  formatPercent,
  formatTimestampToDate,
} from '@/lib/format'

import {
  formatZhipuPlan,
  formatZhipuQuotaMode,
  getZhipuHealth,
  getZhipuRateLimitPercent,
} from '../lib/zhipu-telemetry'
import type { ChannelZhipuTelemetry, ZhipuQuotaWindow } from '../types'
import { ZhipuTelemetryDialog } from './dialogs/zhipu-telemetry-dialog'

function QuotaWindowSummary(props: {
  label: string
  window: ZhipuQuotaWindow
}) {
  const window = props.window
  const reset = window.reset_at ? dayjs.unix(window.reset_at) : null
  let color = 'text-muted-foreground'
  if (window.used_percent >= 100) color = 'text-destructive'
  else if (window.used_percent >= 80) color = 'text-warning'

  return (
    <span className='inline-flex flex-wrap items-center gap-x-1'>
      <span className={color}>{props.label}</span>
      {reset?.isValid() && (
        <time
          className='text-muted-foreground'
          dateTime={reset.toISOString()}
          title={
            window.reset_at_display || formatTimestampToDate(window.reset_at)
          }
        >
          {reset.format('MM-DD HH:mm')}
        </time>
      )}
    </span>
  )
}

export function ZhipuTelemetryCell(props: {
  channelId: number
  data: ChannelZhipuTelemetry
  sensitiveVisible: boolean
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const data = props.data
  const health = getZhipuHealth(data.status, t)
  const rate = getZhipuRateLimitPercent(data)
  let rateColor = 'text-muted-foreground'
  if (rate != null) {
    if (rate > 30) rateColor = 'text-destructive'
    else if (rate >= 10) rateColor = 'text-warning'
    else rateColor = 'text-success'
  }

  return (
    <ZhipuTelemetryDialog
      channelId={props.channelId}
      data={data}
      sensitiveVisible={props.sensitiveVisible}
      trigger={
        <Button
          variant='ghost'
          className='grid h-auto min-h-11 max-w-full justify-start gap-1 px-1 py-1 text-start text-xs break-words whitespace-normal tabular-nums'
        >
          <span className='flex flex-wrap items-center gap-x-2'>
            <StatusBadge
              label={health.label}
              variant={health.variant}
              copyable={false}
            />
            <span>{formatZhipuPlan(data.plan_level)}</span>
            <span className='text-muted-foreground'>
              {formatZhipuQuotaMode(data.quota_mode, t)}
            </span>
          </span>
          <span className='flex flex-wrap items-center gap-x-2'>
            {data.window_5h && (
              <QuotaWindowSummary
                label={t('5h {{percent}}', {
                  percent: formatPercent(data.window_5h.used_percent),
                })}
                window={data.window_5h}
              />
            )}
            {data.window_weekly && (
              <QuotaWindowSummary
                label={t('Weekly {{percent}}', {
                  percent: formatPercent(data.window_weekly.used_percent),
                })}
                window={data.window_weekly}
              />
            )}
          </span>
          <span className={rateColor}>
            {rate == null
              ? t('No requests in 1h')
              : t('Rate limit {{rate}} ({{requests}})', {
                  rate: formatPercent(rate),
                  requests: formatNumber(data.requests_1h, locale),
                })}
          </span>
        </Button>
      }
    />
  )
}
