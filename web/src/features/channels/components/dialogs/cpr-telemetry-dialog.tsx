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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { hasPermission } from '@/lib/admin-permissions'
import {
  formatNumber,
  formatPercent,
  formatTimestampToDate,
} from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { syncCPRChannel } from '../../api'
import { channelsQueryKeys } from '../../lib/channel-actions'
import { cprHealth } from '../../lib/cpr-telemetry'
import type { ChannelCPRTelemetry } from '../../types'

export function CPRTelemetryDialog(props: {
  channelId: number
  data: ChannelCPRTelemetry
  sensitiveVisible: boolean
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const canSync = useAuthStore((state) =>
    hasPermission(state.auth.user, 'channel', 'operate')
  )
  const client = useQueryClient()
  const sync = useMutation({
    mutationFn: syncCPRChannel,
    onSuccess: () => {
      toast.success(t('CPR status synced'))
    },
    onSettled: (_data, _error, channelId) =>
      Promise.all([
        client.invalidateQueries({ queryKey: channelsQueryKeys.lists() }),
        client.invalidateQueries({
          queryKey: channelsQueryKeys.detail(channelId),
        }),
        client.invalidateQueries({ queryKey: channelsQueryKeys.cprStatus() }),
      ]),
  })
  const data = props.data
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const mask = (value?: string) =>
    value && !props.sensitiveVisible ? '••••' : value
  let credits = data.credits_balance
  if (data.has_credits === false) credits = t('None')
  else if (!credits && data.has_credits) credits = t('Available')
  const rows = [
    [t('Account name'), mask(data.account_name)],
    [t('Email'), mask(data.account_email)],
    [t('Remark'), mask(data.account_notes)],
    [t('Plan'), data.plan_type_display || data.plan_type],
    [t('Proxy'), mask(data.proxy_name)],
    [t('Credits balance'), mask(credits)],
    [
      t('OAuth token expiry'),
      data.access_token_expires_at_display ||
        formatTimestampToDate(data.access_token_expires_at),
    ],
    [t('In-flight requests'), formatNumber(data.in_flight, locale)],
    [
      t('Active protection rules'),
      formatNumber(data.protection_rules_count, locale),
    ],
    [t('Rate limited until'), data.rate_limited_until],
    [
      t('Overloads / requests (1h)'),
      `${formatNumber(data.overload_1h, locale)} / ${formatNumber(data.requests_1h, locale)} (${formatPercent(data.overload_rate_1h)})`,
    ],
    [
      t('Last error'),
      mask([data.error_reason, data.error_message].filter(Boolean).join(' · ')),
    ],
    [t('Last synced'), formatTimestampToDate(data.synced_at)],
  ]
  if (data.sync_error) rows.push([t('Sync error'), mask(data.sync_error)])
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('CPR account details')}
      footer={
        canSync && (
          <Button
            disabled={sync.isPending}
            onClick={() => sync.mutate(props.channelId)}
          >
            <RefreshCw className={sync.isPending ? 'animate-spin' : ''} />
            {t('Sync CPR now')}
          </Button>
        )
      }
    >
      <div className='mb-4 space-y-2 rounded-lg border p-3'>
        <div className='flex items-center justify-between gap-2'>
          <span className='text-sm font-medium'>
            {t('Weekly quota')} · {formatPercent(data.weekly_used_percent)}
          </span>
          <StatusBadge {...cprHealth(data.status, t)} copyable={false} />
        </div>
        {data.weekly_used_percent != null && (
          <Progress
            aria-label={t('Weekly quota')}
            value={Math.min(100, Math.max(0, data.weekly_used_percent))}
          />
        )}
        <div className='text-muted-foreground text-xs'>
          {t('Reset time')} ·{' '}
          {data.weekly_reset_at_display ||
            formatTimestampToDate(data.weekly_reset_at)}
        </div>
      </div>
      <dl className='grid grid-cols-1 gap-x-6 gap-y-3 sm:grid-cols-2'>
        {rows.map(([label, value]) => (
          <div key={label}>
            <dt className='text-muted-foreground text-xs'>{label}</dt>
            <dd className='text-sm break-words'>{value || '-'}</dd>
          </div>
        ))}
      </dl>
    </Dialog>
  )
}
