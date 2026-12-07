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
import { useQuery } from '@tanstack/react-query'
import { ChevronDown, ChevronUp, Clock, Crown, RefreshCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { getSelfSubscriptions } from '@/features/subscriptions/api'
import { formatResetPeriod } from '@/features/subscriptions/lib/format'
import type { UserSubscriptionRecord } from '@/features/subscriptions/types'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import dayjs from '@/lib/dayjs'
import { formatQuota } from '@/lib/format'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

function getUsagePercent(usedAmount: number, totalAmount: number): number {
  if (totalAmount <= 0) return 0
  return Math.min(100, Math.round((usedAmount / totalAmount) * 100))
}

function getRemainingDays(endTime: number): number {
  const now = Date.now() / 1000
  if (!endTime || endTime <= now) return 0
  return Math.max(0, Math.ceil((endTime - now) / 86400))
}

function formatDateTime(ts: number): string {
  if (!ts) return '-'
  return dayjs(ts * 1000).format('YYYY-MM-DD HH:mm')
}

function sortRecords(
  records: UserSubscriptionRecord[]
): UserSubscriptionRecord[] {
  return [...records].sort((a, b) => {
    const sortA = a.plan?.sort_order ?? Number.MAX_SAFE_INTEGER
    const sortB = b.plan?.sort_order ?? Number.MAX_SAFE_INTEGER
    if (sortA !== sortB) return sortA - sortB
    return (a.subscription?.id ?? 0) - (b.subscription?.id ?? 0)
  })
}

export function SubscriptionUsagePanel() {
  const { t } = useTranslation()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const isWalletVisible = useIsSidebarModuleVisible('/wallet')
  const [showInactive, setShowInactive] = useState(false)

  const subscriptionsQuery = useQuery({
    queryKey: ['dashboard', 'overview', 'self-subscriptions', userId],
    queryFn: async () => {
      const res = await getSelfSubscriptions()
      if (!res.success || !res.data) {
        return { active: [], all: [] }
      }
      return {
        active: res.data.subscriptions ?? [],
        all: res.data.all_subscriptions ?? res.data.subscriptions ?? [],
      }
    },
    enabled: Boolean(userId),
    staleTime: 30 * 1000,
  })

  const { activeRecords, inactiveRecords } = useMemo(() => {
    const all = subscriptionsQuery.data?.all ?? []
    const now = Date.now() / 1000
    const active: UserSubscriptionRecord[] = []
    const inactive: UserSubscriptionRecord[] = []
    for (const item of all) {
      const sub = item.subscription
      const isActive = sub?.status === 'active' && (sub?.end_time ?? 0) > now
      if (isActive) {
        active.push(item)
      } else {
        inactive.push(item)
      }
    }
    return {
      activeRecords: sortRecords(active),
      inactiveRecords: sortRecords(inactive),
    }
  }, [subscriptionsQuery.data?.all])

  const hasAny = activeRecords.length > 0 || inactiveRecords.length > 0

  // Keep wallet-enabled sites uncluttered when the user has no subscriptions.
  if (isWalletVisible && !subscriptionsQuery.isLoading && !hasAny) {
    return null
  }

  return (
    <div className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
      <div className='flex flex-col gap-3 p-3 sm:gap-4 sm:p-5'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <div className='flex flex-col gap-1'>
            <div className='flex flex-wrap items-center gap-2'>
              <Crown
                className='text-warning size-4 shrink-0'
                aria-hidden='true'
              />
              <h3 className='text-sm font-semibold sm:text-base'>
                {t('My Subscriptions')}
              </h3>
              {!subscriptionsQuery.isLoading && (
                <Badge variant='secondary' className='text-xs font-medium'>
                  {activeRecords.length > 0
                    ? `${activeRecords.length} ${t('active')}`
                    : t('No Active')}
                </Badge>
              )}
            </div>
            <p className='text-muted-foreground text-xs sm:text-sm'>
              {t('Track your active subscription quotas and reset schedules')}
            </p>
          </div>

          <div className='flex items-center gap-2'>
            {inactiveRecords.length > 0 && (
              <Button
                variant='outline'
                size='sm'
                className='h-8 text-xs'
                onClick={() => setShowInactive((prev) => !prev)}
              >
                {showInactive ? (
                  <>
                    <ChevronUp className='size-3.5' />
                    {t('Hide inactive')}
                  </>
                ) : (
                  <>
                    <ChevronDown className='size-3.5' />
                    {t('Show inactive ({{count}})', {
                      count: inactiveRecords.length,
                    })}
                  </>
                )}
              </Button>
            )}
            <Button
              variant='outline'
              size='sm'
              className='h-8 text-xs'
              onClick={() => void subscriptionsQuery.refetch()}
              disabled={subscriptionsQuery.isFetching}
            >
              <RefreshCw
                className={cn(
                  'size-3.5',
                  subscriptionsQuery.isFetching && 'animate-spin'
                )}
              />
              {t('Refresh')}
            </Button>
          </div>
        </div>

        {subscriptionsQuery.isLoading && (
          <div className='grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3'>
            {[0, 1, 2].map((index) => (
              <div
                key={index}
                className='bg-background/60 space-y-2.5 rounded-xl border p-3.5'
              >
                <Skeleton className='h-4 w-40' />
                <Skeleton className='h-3 w-52' />
                <Skeleton className='h-2 w-full' />
                <Skeleton className='h-3 w-36' />
              </div>
            ))}
          </div>
        )}

        {!subscriptionsQuery.isLoading && activeRecords.length > 0 && (
          <div className='grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3'>
            {activeRecords.map((record) => {
              const sub = record.subscription
              const plan = record.plan
              const totalAmount = Number(sub?.amount_total || 0)
              const usedAmount = Number(sub?.amount_used || 0)
              const remainAmount =
                totalAmount > 0 ? Math.max(0, totalAmount - usedAmount) : 0
              const usagePercent = getUsagePercent(usedAmount, totalAmount)
              const remainDays = getRemainingDays(sub?.end_time || 0)
              const nextResetTime = sub?.next_reset_time ?? 0
              const isDepleted = totalAmount > 0 && usagePercent >= 100
              const isHigh = totalAmount > 0 && usagePercent >= 80 && !isDepleted

              return (
                <div
                  key={sub.id}
                  className='bg-background/60 flex flex-col justify-between gap-2.5 rounded-xl border p-3.5'
                >
                  <div className='space-y-1'>
                    <div className='flex items-start justify-between gap-2'>
                      <span className='text-sm leading-snug font-semibold'>
                        {plan?.title ||
                          `${t('Subscription')} #${sub.id}`}
                      </span>
                      <div className='flex shrink-0 items-center gap-1.5'>
                        {plan?.quota_reset_period &&
                          plan.quota_reset_period !== 'never' && (
                            <Badge
                              variant='outline'
                              className='text-[11px] font-normal'
                            >
                              {formatResetPeriod(plan, t)}
                            </Badge>
                          )}
                        <StatusBadge
                          label={t('Active')}
                          variant='success'
                          copyable={false}
                        />
                      </div>
                    </div>
                    {plan?.subtitle && (
                      <p className='text-muted-foreground text-xs'>
                        {plan.subtitle}
                      </p>
                    )}
                  </div>

                  <div className='space-y-1.5'>
                    {totalAmount > 0 ? (
                      <>
                        <div className='flex items-baseline justify-between gap-2 text-xs tabular-nums'>
                          <span className='font-medium'>
                            {formatQuota(usedAmount)} /{' '}
                            {formatQuota(totalAmount)}
                          </span>
                          <span
                            className={cn(
                              'font-semibold',
                              isDepleted && 'text-destructive',
                              isHigh && 'text-warning',
                              !isDepleted && !isHigh && 'text-muted-foreground'
                            )}
                          >
                            {t('Used')} {usagePercent}%
                          </span>
                        </div>
                        <Progress
                          value={usagePercent}
                          className={cn(
                            '[&_[data-slot=progress-track]]:h-2',
                            isDepleted &&
                              '[&_[data-slot=progress-indicator]]:bg-destructive',
                            isHigh &&
                              '[&_[data-slot=progress-indicator]]:bg-warning'
                          )}
                        />
                        <div className='text-muted-foreground flex items-center justify-between text-xs tabular-nums'>
                          <span>
                            {t('Remaining')}: {formatQuota(remainAmount)}
                          </span>
                          <span>
                            {t('{{count}} days remaining', {
                              count: remainDays,
                            })}
                          </span>
                        </div>
                      </>
                    ) : (
                      <div className='text-muted-foreground flex items-center justify-between text-xs'>
                        <span>
                          {t('Total Quota')}: {t('Unlimited')}
                        </span>
                        <span>
                          {t('{{count}} days remaining', {
                            count: remainDays,
                          })}
                        </span>
                      </div>
                    )}
                  </div>

                  {nextResetTime > 0 && (
                    <div className='text-muted-foreground flex items-center gap-1.5 border-t pt-2 text-[11px] tabular-nums'>
                      <Clock className='size-3 shrink-0' aria-hidden='true' />
                      <span>
                        {t('Next reset')}: {formatDateTime(nextResetTime)}
                      </span>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}

        {!subscriptionsQuery.isLoading && activeRecords.length === 0 && (
          <div className='bg-background/40 text-muted-foreground rounded-xl border border-dashed px-4 py-5 text-center text-xs sm:text-sm'>
            {t('No active subscriptions')}
          </div>
        )}

        {showInactive && inactiveRecords.length > 0 && (
          <div className='grid grid-cols-1 gap-2.5 border-t pt-3 md:grid-cols-2 xl:grid-cols-3'>
            {inactiveRecords.map((record) => {
              const sub = record.subscription
              const plan = record.plan
              const isCancelled = sub?.status === 'cancelled'
              const totalAmount = Number(sub?.amount_total || 0)
              const usedAmount = Number(sub?.amount_used || 0)
              return (
                <div
                  key={sub.id}
                  className='bg-muted/30 flex flex-col gap-1.5 rounded-xl border p-3 text-xs opacity-80'
                >
                  <div className='flex items-center justify-between gap-2'>
                    <span className='truncate font-medium'>
                      {plan?.title || `${t('Subscription')} #${sub.id}`}
                    </span>
                    <StatusBadge
                      label={isCancelled ? t('Cancelled') : t('Expired')}
                      variant='neutral'
                      copyable={false}
                    />
                  </div>
                  <div className='text-muted-foreground flex items-center justify-between tabular-nums'>
                    <span>
                      {totalAmount > 0
                        ? `${formatQuota(usedAmount)} / ${formatQuota(totalAmount)}`
                        : t('Unlimited')}
                    </span>
                    <span>
                      {isCancelled ? t('Cancelled at') : t('Expired at')}{' '}
                      {formatDateTime(sub?.end_time || 0)}
                    </span>
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </div>
    </div>
  )
}
