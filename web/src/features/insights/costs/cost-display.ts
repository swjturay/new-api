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

import { formatNumber } from '@/lib/format'

export function usdFormatter(locale: string | undefined) {
  // Insights amounts are always USD, regardless of the gateway quota display settings.
  const formatter = new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'USD',
    currencyDisplay: 'narrowSymbol',
  })
  return (value: string | number) => formatter.format(Number(value))
}

export function savingsColor(value: number | string | null) {
  if (Number(value) < 0) return 'text-red-700 dark:text-red-400'
  if (Number(value) > 0) return 'text-emerald-700 dark:text-emerald-400'
}

export function completionCount(
  completed: number,
  total: number,
  locale: string | undefined
) {
  return `${formatNumber(completed, locale)} / ${formatNumber(total, locale)}`
}

export function paymentLabel(t: TFunction, method: string) {
  switch (method) {
    case 'subscription':
      return t('Subscription')
    case 'payg':
      return t('Pay as you go')
    case 'other':
      return t('Other')
    default:
      return method
  }
}

export function statusLabel(t: TFunction, status: string) {
  switch (status) {
    case 'active':
      return t('Active')
    case 'disabled':
      return t('Disabled')
    case 'archived':
      return t('Archived')
    case 'deleted':
      return t('Deleted')
    default:
      return status
  }
}
