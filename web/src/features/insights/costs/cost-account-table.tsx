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
import {
  getCoreRowModel,
  useReactTable,
  type ColumnDef,
} from '@tanstack/react-table'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePagination, DataTableView } from '@/components/data-table'
import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { cprHealth } from '@/features/channels/lib/cpr-telemetry'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { InsightsSelect } from '../components/insights-select'
import { formatMetric } from '../departments/analytics'
import {
  paymentLabel,
  savingsColor,
  statusLabel,
  usdFormatter,
} from './cost-display'
import type { CostAccountItem, CostDashboard } from './types'

const PAGE_SIZES = [20, 50, 100].map((size) => ({
  value: String(size),
  label: String(size),
}))

export function CostAccountTable(props: {
  accounts: CostDashboard['accounts']
  canEdit: boolean
  updating: boolean
  timezone: string
  onEdit: (account: CostAccountItem) => void
  onPageChange: (page: number) => void
  onPageSizeChange: (size: number) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { canEdit, onEdit, timezone, updating } = props
  const columns = useMemo<ColumnDef<CostAccountItem>[]>(() => {
    const money = usdFormatter(locale)
    const date = new Intl.DateTimeFormat(locale, {
      dateStyle: 'medium',
      timeStyle: 'short',
      timeZone: timezone,
    })
    const definitions: ColumnDef<CostAccountItem>[] = [
      {
        id: 'account',
        header: t('Account'),
        cell: ({ row }) => <AccountIdentity account={row.original} />,
      },
      {
        id: 'platform',
        header: t('Platform'),
        cell: ({ row }) => (
          <>
            {row.original.platform}
            <div data-table-text='secondary' className='text-muted-foreground'>
              {row.original.auth_type}
            </div>
          </>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: ({ row: { original: item } }) => (
          <div className='flex flex-col items-start gap-1'>
            <Badge variant='outline'>
              {statusLabel(t, item.is_archived ? 'archived' : item.status)}
            </Badge>
            {item.deleted_month && (
              <span
                data-table-text='secondary'
                className='text-muted-foreground'
              >
                {t('Deleted in {{month}}', { month: item.deleted_month })}
              </span>
            )}
            {!item.registered && (
              <Badge variant='secondary'>{t('Unregistered')}</Badge>
            )}
          </div>
        ),
      },
      {
        id: 'contributor',
        header: t('Contributor'),
        cell: ({ row: { original: item } }) => (
          <>
            {item.contributor?.name ?? '—'}
            {item.contributor?.department && (
              <div
                data-table-text='secondary'
                className='text-muted-foreground'
              >
                {item.contributor.department}
              </div>
            )}
          </>
        ),
      },
      {
        id: 'payment',
        header: t('Payment method'),
        cell: ({ row }) =>
          row.original.payment_method
            ? paymentLabel(t, row.original.payment_method)
            : '—',
      },
      {
        id: 'requests',
        header: t('Requests'),
        cell: ({ row }) => formatNumber(row.original.request_count, locale),
      },
      {
        id: 'tokens',
        header: t('Tokens'),
        cell: ({ row }) => formatNumber(row.original.tokens, locale),
      },
      {
        id: 'estimate',
        header: t('Estimated price'),
        cell: ({ row }) => money(row.original.platform_cost),
      },
      {
        id: 'actual',
        header: t('Actual cost'),
        cell: ({ row }) =>
          row.original.actual_cost === null ? (
            <Badge variant='outline'>{t('Not entered')}</Badge>
          ) : (
            money(row.original.actual_cost)
          ),
      },
      {
        id: 'savings',
        header: t('Cost savings'),
        cell: ({ row }) => (
          <span className={savingsColor(row.original.savings)}>
            {row.original.savings === null ? '—' : money(row.original.savings)}
          </span>
        ),
      },
      {
        id: 'notes',
        header: t('Notes'),
        cell: ({ row }) => (
          <div className='max-w-44 truncate' title={row.original.notes}>
            {row.original.notes || '—'}
          </div>
        ),
      },
      {
        id: 'updated',
        header: t('Last modified'),
        cell: ({ row: { original: item } }) =>
          item.updated_at === null ? (
            '—'
          ) : (
            <>
              {item.updated_by?.name}
              <div
                className='text-muted-foreground'
                data-table-text='secondary'
              >
                {date.format(item.updated_at * 1000)}
              </div>
            </>
          ),
      },
    ]
    if (canEdit) {
      definitions.push({
        id: 'actions',
        header: () => <span className='sr-only'>{t('Actions')}</span>,
        cell: ({ row }) => (
          <Button
            size='sm'
            variant='outline'
            disabled={updating}
            onClick={() => onEdit(row.original)}
          >
            {row.original.registered ? t('Edit') : t('Register account')}
          </Button>
        ),
      })
    }
    return definitions
  }, [canEdit, locale, onEdit, t, timezone, updating])

  const pagination = {
    pageIndex: props.accounts.page - 1,
    pageSize: props.accounts.page_size,
  }
  const table = useReactTable({
    columns,
    data: props.accounts.items,
    getCoreRowModel: getCoreRowModel(),
    getRowId: (item) => item.account_key,
    manualPagination: true,
    pageCount: props.accounts.pages,
    rowCount: props.accounts.total,
    state: { pagination },
    onPaginationChange: (updater) => {
      if (props.updating) return
      const next = typeof updater === 'function' ? updater(pagination) : updater
      props.onPageChange(next.pageIndex + 1)
    },
  })

  return (
    <div className='space-y-3' aria-busy={props.updating}>
      <DataTableView
        table={table}
        containerProps={{ role: 'region', 'aria-label': t('Monthly accounts') }}
      />
      <div className='flex flex-wrap items-center gap-3 sm:flex-nowrap'>
        <InsightsSelect
          label={t('Rows per page')}
          value={String(props.accounts.page_size)}
          items={PAGE_SIZES}
          onChange={(size) => props.onPageSizeChange(Number(size))}
        />
        <DataTablePagination table={table} compact />
      </div>
    </div>
  )
}

function AccountIdentity(props: { account: CostAccountItem }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const account = props.account
  const telemetry = account.cpr_telemetry
  return (
    <div className='min-w-38 space-y-1'>
      <div className='max-w-64 truncate' title={account.name}>
        {account.name}
      </div>
      <div
        className='text-muted-foreground max-w-64 truncate'
        data-table-text='secondary'
        title={account.account_key}
      >
        {account.account_key}
      </div>
      {account.inherited && account.configuration_month && (
        <div data-table-text='secondary' className='text-muted-foreground'>
          {t('Inherited from {{month}}', {
            month: account.configuration_month,
          })}
        </div>
      )}
      {telemetry && (
        <div
          className='flex max-w-64 flex-wrap items-center gap-1'
          aria-label={t('CPR telemetry')}
        >
          {telemetry.plan_type_display && (
            <Badge variant='outline'>CPR {telemetry.plan_type_display}</Badge>
          )}
          {telemetry.weekly_used_percent !== null && (
            <Badge variant='secondary'>
              {t('Weekly {{percent}}', {
                percent: formatMetric(
                  telemetry.weekly_used_percent / 100,
                  locale,
                  { percent: true }
                ),
              })}
            </Badge>
          )}
          <StatusBadge {...cprHealth(telemetry.status, t)} copyable={false} />
        </div>
      )}
    </div>
  )
}
