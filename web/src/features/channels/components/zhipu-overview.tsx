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

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { hasPermission } from '@/lib/admin-permissions'
import { formatNumber, formatTimestampToDate } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { syncZhipuChannels } from '../api'
import { channelsQueryKeys } from '../lib/channel-actions'
import { getZhipuFilter, type ZhipuFilter } from '../lib/zhipu-telemetry'
import type { Channel, ZhipuStatus } from '../types'

export function ZhipuOverview(props: {
  channels: Channel[]
  status?: ZhipuStatus
  filter: ZhipuFilter | null
  onChange: (filter: ZhipuFilter | null) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canSync = useAuthStore((state) =>
    hasPermission(state.auth.user, 'channel', 'operate')
  )
  const client = useQueryClient()
  const sync = useMutation({
    mutationFn: syncZhipuChannels,
    onSuccess: (result) => {
      const message = t(
        'Synced {{synced}} · Auto-disabled {{disabled}} · Auto-enabled {{enabled}}',
        {
          synced: formatNumber(result.synced, locale),
          disabled: formatNumber(result.auto_disabled, locale),
          enabled: formatNumber(result.auto_enabled, locale),
        }
      )
      if (result.errors?.length) {
        toast.warning(message, { description: t('Sync error') })
      } else {
        toast.success(message)
      }
    },
    onSettled: () =>
      client.invalidateQueries({ queryKey: channelsQueryKeys.all }),
  })

  const counts = { healthy: 0, exhausted: 0, error: 0 }
  for (const channel of props.channels) {
    const filter = getZhipuFilter(channel.zhipu_telemetry)
    if (filter) counts[filter]++
  }
  const filters: { value: ZhipuFilter; label: string }[] = [
    { value: 'healthy', label: t('Healthy') },
    { value: 'exhausted', label: t('Exhausted') },
    { value: 'error', label: t('Error') },
  ]

  return (
    <div className='mb-2 flex shrink-0 flex-wrap items-center gap-1.5 rounded-lg border px-2 py-1.5'>
      <span className='text-muted-foreground px-1 text-xs'>
        {t('Zhipu on this page')}
      </span>
      {filters.map(({ value, label }) => (
        <Button
          key={value}
          size='xs'
          variant={value === props.filter ? 'secondary' : 'outline'}
          aria-pressed={value === props.filter}
          onClick={() => props.onChange(value === props.filter ? null : value)}
        >
          {label}{' '}
          <span className='tabular-nums'>
            {formatNumber(counts[value], locale)}
          </span>
        </Button>
      ))}
      {props.status && (
        <>
          <StatusBadge
            label={
              props.status.auto_linkage
                ? t('Auto-linkage on')
                : t('Auto-linkage off')
            }
            variant={props.status.auto_linkage ? 'success' : 'neutral'}
            copyable={false}
          />
          <span className='text-muted-foreground px-1 text-xs tabular-nums'>
            {t('Last synced')} ·{' '}
            {formatTimestampToDate(props.status.last_synced_at)}
          </span>
        </>
      )}
      {canSync && (
        <Button
          size='sm'
          variant='ghost'
          className='ms-auto'
          disabled={sync.isPending}
          onClick={() => sync.mutate()}
        >
          <RefreshCw
            aria-hidden='true'
            className={sync.isPending ? 'animate-spin' : ''}
          />
          {t('Sync Zhipu Now')}
        </Button>
      )}
    </div>
  )
}
