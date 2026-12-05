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
import type { ReactElement, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { hasPermission } from '@/lib/admin-permissions'
import {
  formatNumber,
  formatPercent,
  formatTimestampToDate,
} from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { syncChannelZhipu } from '../../api'
import { channelsQueryKeys } from '../../lib/channel-actions'
import {
  formatZhipuPlan,
  formatZhipuQuotaMode,
  getZhipuHealth,
  getZhipuRateLimitPercent,
} from '../../lib/zhipu-telemetry'
import type { ChannelZhipuTelemetry, ZhipuQuotaWindow } from '../../types'

function ZhipuQuotaSection(props: {
  label: string
  window?: ZhipuQuotaWindow | null
  children?: ReactNode
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const window = props.window
  const formatQuota = new Intl.NumberFormat(locale, {
    maximumSignificantDigits: 21,
  }).format
  return (
    <section className='space-y-1 rounded-lg border p-3'>
      <h3 className='text-sm font-medium'>{props.label}</h3>
      <p className='text-sm tabular-nums'>
        {window && (window.used != null || window.limit != null)
          ? `${window.used == null ? '-' : formatQuota(window.used)} / ${window.limit == null ? '-' : formatQuota(window.limit)} (${formatPercent(window.used_percent)})`
          : formatPercent(window?.used_percent)}
      </p>
      {window?.remaining != null && (
        <p className='text-muted-foreground text-xs tabular-nums'>
          {t('Remaining')} · {formatQuota(window.remaining)}
        </p>
      )}
      {(window?.reset_at_display || !!window?.reset_at) && (
        <p className='text-muted-foreground text-xs tabular-nums'>
          {t('Reset time')} ·{' '}
          {window.reset_at_display || formatTimestampToDate(window.reset_at)}
        </p>
      )}
      {props.children}
    </section>
  )
}

function ZhipuSyncButton(props: { channelId: number }) {
  const { t } = useTranslation()
  const client = useQueryClient()
  const sync = useMutation({
    mutationFn: syncChannelZhipu,
    onSuccess: () => toast.success(t('Zhipu status synced')),
    onSettled: (_data, _error, channelId) =>
      Promise.all([
        client.invalidateQueries({ queryKey: channelsQueryKeys.lists() }),
        client.invalidateQueries({
          queryKey: channelsQueryKeys.detail(channelId),
        }),
        client.invalidateQueries({ queryKey: channelsQueryKeys.zhipuStatus() }),
      ]),
  })

  return (
    <Button
      disabled={sync.isPending}
      onClick={() => sync.mutate(props.channelId)}
    >
      <RefreshCw
        aria-hidden='true'
        className={sync.isPending ? 'animate-spin' : ''}
      />
      {t('Sync now')}
    </Button>
  )
}

export function ZhipuTelemetryDialog(props: {
  channelId: number
  data: ChannelZhipuTelemetry
  sensitiveVisible: boolean
  trigger: ReactElement
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canSync = useAuthStore((state) =>
    hasPermission(state.auth.user, 'channel', 'operate')
  )
  const data = props.data
  const health = getZhipuHealth(data.status, t)
  const rate = getZhipuRateLimitPercent(data)

  return (
    <Dialog
      trigger={props.trigger}
      title={t('Zhipu Coding Plan details')}
      footer={canSync && <ZhipuSyncButton channelId={props.channelId} />}
      bodyClassName='space-y-3'
    >
      <dl className='grid grid-cols-2 gap-3 text-sm'>
        <div>
          <dt className='text-muted-foreground text-xs'>{t('Status')}</dt>
          <dd>
            <StatusBadge
              label={health.label}
              variant={health.variant}
              copyable={false}
              className='-ms-1.5'
            />
          </dd>
        </div>
        <div>
          <dt className='text-muted-foreground text-xs'>{t('Plan')}</dt>
          <dd>{formatZhipuPlan(data.plan_level)}</dd>
        </div>
        <div>
          <dt className='text-muted-foreground text-xs'>{t('Quota mode')}</dt>
          <dd>{formatZhipuQuotaMode(data.quota_mode, t)}</dd>
        </div>
        <div>
          <dt className='text-muted-foreground text-xs'>{t('Last synced')}</dt>
          <dd className='tabular-nums'>
            {formatTimestampToDate(data.synced_at)}
          </dd>
        </div>
      </dl>
      <ZhipuQuotaSection label={t('5h Window')} window={data.window_5h} />
      {data.window_weekly && (
        <ZhipuQuotaSection
          label={t('Weekly Window')}
          window={data.window_weekly}
        />
      )}
      {data.window_monthly && (
        <ZhipuQuotaSection
          label={t('Monthly MCP / Tools')}
          window={data.window_monthly}
        >
          {!!data.window_monthly.usage_details?.length && (
            <dl className='grid grid-cols-1 gap-x-4 gap-y-1 border-t pt-2 text-xs sm:grid-cols-2'>
              {data.window_monthly.usage_details.map((detail) => (
                <div
                  key={detail.model_code}
                  className='flex items-baseline justify-between gap-2'
                >
                  <dt className='text-muted-foreground break-all'>
                    {detail.model_code}
                  </dt>
                  <dd className='tabular-nums'>
                    {formatNumber(detail.usage, locale)}
                  </dd>
                </div>
              ))}
            </dl>
          )}
        </ZhipuQuotaSection>
      )}
      <section className='space-y-1 rounded-lg border p-3'>
        <h3 className='text-sm font-medium'>
          {t('Rate limits / requests (1h)')}
        </h3>
        <p className='text-sm tabular-nums'>
          {formatNumber(data.rate_limit_1h, locale)} /{' '}
          {formatNumber(data.requests_1h, locale)}
          {rate != null && ` (${formatPercent(rate)})`}
        </p>
      </section>
      {data.sync_error && (
        <Alert variant='destructive'>
          <AlertTitle>{t('Sync error')}</AlertTitle>
          <AlertDescription className='break-words'>
            {props.sensitiveVisible ? data.sync_error : '••••'}
          </AlertDescription>
        </Alert>
      )}
    </Dialog>
  )
}
