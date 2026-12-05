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

import type { ChannelZhipuTelemetry } from '../types'

export type ZhipuFilter = 'healthy' | 'exhausted' | 'error'

export function getZhipuFilter(
  data: ChannelZhipuTelemetry | null | undefined
): ZhipuFilter | undefined {
  switch (data?.status) {
    case 'normal':
      return 'healthy'
    case 'quota_5h_exhausted':
    case 'quota_weekly_exhausted':
      return 'exhausted'
    case 'auth_error':
    case 'error':
      return 'error'
  }
}

export function getZhipuHealth(
  status: string,
  t: TFunction
): { label: string; variant: StatusVariant } {
  switch (status) {
    case 'normal':
      return { label: t('Normal'), variant: 'success' }
    case 'quota_5h_exhausted':
      return { label: t('5h Exhausted'), variant: 'danger' }
    case 'quota_weekly_exhausted':
      return { label: t('Weekly Exhausted'), variant: 'danger' }
    case 'auth_error':
      return { label: t('Auth Error'), variant: 'danger' }
    case 'error':
      return { label: t('Error'), variant: 'danger' }
    default:
      return { label: t('Unknown'), variant: 'neutral' }
  }
}

export function formatZhipuPlan(level: string): string {
  switch (level.trim().toLowerCase()) {
    case 'max':
      return 'GLM Max'
    case 'pro':
      return 'GLM Pro'
    case 'lite':
      return 'GLM Lite'
    default:
      return level || '-'
  }
}

export function formatZhipuQuotaMode(mode: string, t: TFunction): string {
  if (mode === 'credit') return t('Credit')
  if (mode === 'token') return t('Token', { context: 'quota' })
  return t('Unknown')
}

export function getZhipuRateLimitPercent(
  data: ChannelZhipuTelemetry
): number | null {
  if (data.requests_1h === 0) return null
  return (
    data.rate_limit_rate_1h ?? (data.rate_limit_1h / data.requests_1h) * 100
  )
}
