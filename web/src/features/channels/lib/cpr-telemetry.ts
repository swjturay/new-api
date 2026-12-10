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
import type { TFunction } from 'i18next'

import type { StatusVariant } from '@/components/status-badge'

import type { ChannelCPRTelemetry } from '../types'

export type CPRFilter =
  | 'normal'
  | 'quota_exhausted'
  | 'quota_paused'
  | 'error'
  | 'high_overload'

export function matchesCPRFilter(
  data: ChannelCPRTelemetry | null | undefined,
  filter: CPRFilter
) {
  if (filter === 'high_overload') {
    return data?.requests_1h !== 0 && (data?.overload_rate_1h ?? 0) > 30
  }
  return data?.status === filter
}

export function cprHealth(
  status: string | undefined,
  t: TFunction
): { label: string; variant: StatusVariant } {
  switch (status) {
    case 'normal':
      return { label: t('Normal'), variant: 'success' }
    case 'quota_exhausted':
      return { label: t('Quota exhausted'), variant: 'danger' }
    case 'quota_paused':
      return { label: t('Quota Paused'), variant: 'warning' }
    case 'error':
      return { label: t('Credential error'), variant: 'danger' }
    case 'protected':
      return { label: t('Partially protected'), variant: 'warning' }
    case 'off_duty':
      return { label: t('Off duty'), variant: 'neutral' }
    case 'disabled':
      return { label: t('Account disabled'), variant: 'neutral' }
    default:
      return { label: status || t('Unknown'), variant: 'neutral' }
  }
}
