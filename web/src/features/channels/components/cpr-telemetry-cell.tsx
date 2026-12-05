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
import { useState } from 'react'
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

import { cprHealth } from '../lib/cpr-telemetry'
import type { Channel } from '../types'
import { CPRTelemetryDialog } from './dialogs/cpr-telemetry-dialog'

export function CPRTelemetryCell(props: {
  channel: Channel
  sensitiveVisible: boolean
}) {
  const { t, i18n } = useTranslation()
  const [open, setOpen] = useState(false)
  const data = props.channel.cpr_telemetry
  if (!data) return <span className='text-muted-foreground'>-</span>

  const used = data.weekly_used_percent ?? 0
  const rate = data.overload_rate_1h
  let quotaColor = 'text-muted-foreground'
  if (used >= 100 || data.limit_reached) quotaColor = 'text-destructive'
  else if (used >= 80) quotaColor = 'text-warning'
  let overloadColor = 'text-muted-foreground'
  if (rate != null && data.requests_1h !== 0) {
    if (rate > 30) overloadColor = 'text-destructive'
    else if (rate >= 10) overloadColor = 'text-warning'
    else overloadColor = 'text-success'
  }
  const plan = [
    data.plan_type_display || data.plan_type,
    data.proxy_name && (props.sensitiveVisible ? data.proxy_name : '••••'),
  ]
    .filter(Boolean)
    .join(' · ')
  const reset =
    data.weekly_reset_at_display || formatTimestampToDate(data.weekly_reset_at)
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  return (
    <>
      <Button
        variant='ghost'
        className='grid h-auto max-w-full justify-start gap-1 px-1 py-1 text-start text-xs tabular-nums'
        aria-haspopup='dialog'
        onClick={() => setOpen(true)}
      >
        <span className='flex min-w-0 items-center gap-2'>
          <StatusBadge {...cprHealth(data.status, t)} copyable={false} />
          <span className='truncate'>{plan || '-'}</span>
        </span>
        <span className='flex items-center gap-2'>
          <span className={quotaColor}>
            {t('Weekly {{percent}}', {
              percent: formatPercent(data.weekly_used_percent),
            })}
          </span>
          <span className='text-muted-foreground' title={reset}>
            {data.weekly_reset_at
              ? dayjs.unix(data.weekly_reset_at).format('MM-DD HH:mm')
              : reset}
          </span>
        </span>
        <span className={overloadColor}>
          {data.requests_1h === 0
            ? t('No requests in 1h')
            : t('Overload {{rate}} ({{requests}})', {
                rate: formatPercent(rate),
                requests: formatNumber(data.requests_1h, locale),
              })}
        </span>
      </Button>
      {open && (
        <CPRTelemetryDialog
          channelId={props.channel.id}
          data={data}
          sensitiveVisible={props.sensitiveVisible}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  )
}
