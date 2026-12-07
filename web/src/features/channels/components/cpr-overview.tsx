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

import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { hasPermission } from '@/lib/admin-permissions'
import { formatNumber } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

import { syncAllCPRChannels } from '../api'
import { channelsQueryKeys } from '../lib/channel-actions'
import {
  cprHealth,
  matchesCPRFilter,
  type CPRFilter,
} from '../lib/cpr-telemetry'
import type { Channel } from '../types'

const filters: CPRFilter[] = [
  'normal',
  'quota_exhausted',
  'quota_paused',
  'error',
  'high_overload',
]

export function CPROverview(props: {
  channels: Channel[]
  filter: CPRFilter | null
  onChange: (filter: CPRFilter | null) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const canSync = useAuthStore((state) =>
    hasPermission(state.auth.user, 'channel', 'operate')
  )
  const client = useQueryClient()
  const sync = useMutation({
    mutationFn: syncAllCPRChannels,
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
      } else toast.success(message)
    },
    onSettled: () =>
      client.invalidateQueries({ queryKey: channelsQueryKeys.all }),
  })
  return (
    <div className='mb-2 flex shrink-0 flex-wrap items-center gap-1.5 rounded-lg border px-2 py-1.5'>
      <span className='text-muted-foreground px-1 text-xs'>
        {t('CPR on this page')}
      </span>
      {filters.map((filter) => (
        <Button
          key={filter}
          size='xs'
          variant={filter === props.filter ? 'secondary' : 'outline'}
          aria-pressed={filter === props.filter}
          onClick={() =>
            props.onChange(filter === props.filter ? null : filter)
          }
        >
          {filter === 'high_overload'
            ? t('High overload (>30%)')
            : cprHealth(filter, t).label}{' '}
          <span className='tabular-nums'>
            {formatNumber(
              props.channels.filter((channel) =>
                matchesCPRFilter(channel.cpr_telemetry, filter)
              ).length,
              locale
            )}
          </span>
        </Button>
      ))}
      {canSync && (
        <Button
          size='sm'
          variant='ghost'
          className='ms-auto'
          disabled={sync.isPending}
          onClick={() => sync.mutate()}
        >
          <RefreshCw className={sync.isPending ? 'animate-spin' : ''} />
          {t('Sync CPR status')}
        </Button>
      )}
    </div>
  )
}
