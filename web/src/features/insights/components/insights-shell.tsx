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
import { useIsFetching, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import {
  BarChart3,
  Building2,
  ChevronDown,
  CircleDollarSign,
  ExternalLink,
  LogOut,
  Moon,
  RefreshCw,
  ShieldAlert,
  Sun,
} from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { SignOutDialog } from '@/components/sign-out-dialog'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { PortalContainerContext } from '@/components/ui/portal-container'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { useTheme } from '@/context/theme-provider'
import { toIntlLocale } from '@/i18n/languages'
import { ROLE } from '@/lib/roles'
import { readCachedStatus } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { selectCanViewInsights } from '../access'
import {
  clearInsightsQueries,
  INSIGHTS_QUERY_KEY,
  insightsBootstrap,
} from '../api'
import '../insights-theme.css'
import { InsightsContext } from './insights-context'
import { useInsightsPermission } from './use-insights-permission'

const tabs = [
  { to: '/insights/departments', labelKey: 'Department Data', icon: Building2 },
  { to: '/insights/costs', labelKey: 'Cost Data', icon: CircleDollarSign },
] as const

export function InsightsShell(props: { children: ReactNode }) {
  const identity = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  return (
    <div className='insights-root'>
      <InsightsAccessLayout key={identity}>
        {props.children}
      </InsightsAccessLayout>
    </div>
  )
}

function InsightsAccessLayout(props: { children: ReactNode }) {
  const { t } = useTranslation()
  const sessionCanView = useAuthStore(selectCanViewInsights)
  const [bootstrapDenied, setBootstrapDenied] = useState(false)
  const canView = sessionCanView && !bootstrapDenied
  const client = useQueryClient()

  useEffect(() => {
    if (!canView) clearInsightsQueries(client)
  }, [canView, client])

  if (!canView) {
    return (
      <main className='insights-main'>
        <div className='insights-panel py-12'>
          <EmptyState
            icon={ShieldAlert}
            title={t('Access Forbidden')}
            description={t(
              'Your account does not have access to AI Infrastructure Insights.'
            )}
            action={
              <Button
                variant='outline'
                render={
                  <Link
                    to='/dashboard/$section'
                    params={{ section: 'overview' }}
                  />
                }
              >
                {t('Overview')}
              </Button>
            }
          />
        </div>
      </main>
    )
  }

  return (
    <InsightsWorkspace onBootstrapDenied={setBootstrapDenied}>
      {props.children}
    </InsightsWorkspace>
  )
}

function InsightsWorkspace(props: {
  children: ReactNode
  onBootstrapDenied: (denied: boolean) => void
}) {
  const { onBootstrapDenied } = props
  const [autoRefresh, setAutoRefresh] = useState(true)
  const [signOutOpen, setSignOutOpen] = useState(false)
  const permission = useInsightsPermission(autoRefresh)
  const scope = useId()
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const { resolvedTheme, setTheme } = useTheme()
  const user = useAuthStore((state) => state.auth.user)
  const protectedRegion = useRef<HTMLDivElement>(null)
  const verified = permission.state === 'verified'
  const bootstrap = useQuery({ ...insightsBootstrap(scope), enabled: verified })
  const bootstrapDenied = bootstrap.data?.can_view_insights === false
  useEffect(() => {
    if (bootstrapDenied) onBootstrapDenied(true)
  }, [bootstrapDenied, onBootstrapDenied])

  const fetching = useIsFetching({ queryKey: INSIGHTS_QUERY_KEY }) > 0
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const timezone = bootstrapDenied ? undefined : bootstrap.data?.timezone
  const updatedAt =
    timezone && bootstrap.dataUpdatedAt
      ? new Intl.DateTimeFormat(locale, {
          timeZone: timezone,
          dateStyle: 'short',
          timeStyle: 'medium',
        }).format(bootstrap.dataUpdatedAt)
      : undefined

  const isDark = resolvedTheme === 'dark'
  const isAdmin = (user?.role ?? 0) >= ROLE.ADMIN
  const identity = user?.display_name || user?.username || user?.email || 'User'
  const initial = identity.slice(0, 1).toUpperCase()
  const consoleName = readCachedStatus()?.system_name || 'New API'
  const returnLabel = locale?.startsWith('zh')
    ? `返回${consoleName}`
    : `Back to ${consoleName}`

  return (
    <TooltipProvider delay={250}>
      <header className='insights-header'>
        <div className='insights-header__inner'>
          <Link
            to='/dashboard/$section'
            params={{ section: 'overview' }}
            className='insights-brand'
            aria-label={returnLabel}
          >
            <span className='insights-brand__icon'>
              <BarChart3 aria-hidden='true' />
            </span>
            <span className='insights-brand__name'>
              {t('AI Infrastructure Insights')}
            </span>
          </Link>

          <nav
            aria-label={t('AI Infrastructure Insights')}
            className='insights-module-tabs'
          >
            {tabs.map((tab) => {
              const Icon = tab.icon
              return (
                <Link key={tab.to} to={tab.to} className='insights-module-tab'>
                  <Icon aria-hidden='true' />
                  <span>{t(tab.labelKey)}</span>
                </Link>
              )
            })}
          </nav>

          <div className='insights-header-actions'>
            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type='button'
                    className='insights-icon-btn'
                    disabled={!verified || fetching}
                    aria-label={t('Refresh')}
                    onClick={() =>
                      void client.invalidateQueries({
                        queryKey: INSIGHTS_QUERY_KEY,
                      })
                    }
                  />
                }
              >
                <RefreshCw
                  aria-hidden='true'
                  className={fetching ? 'motion-safe:animate-spin' : undefined}
                />
              </TooltipTrigger>
              <TooltipContent>
                {verified && updatedAt
                  ? t('Last updated {{time}}', { time: updatedAt })
                  : t('Refresh')}
              </TooltipContent>
            </Tooltip>

            <Tooltip>
              <TooltipTrigger
                render={
                  <button
                    type='button'
                    className='insights-icon-btn'
                    aria-label={
                      isDark ? t('Switch to light mode') : t('Switch to dark mode')
                    }
                    onClick={() => setTheme(isDark ? 'light' : 'dark')}
                  />
                }
              >
                {isDark ? (
                  <Sun aria-hidden='true' />
                ) : (
                  <Moon aria-hidden='true' />
                )}
              </TooltipTrigger>
              <TooltipContent>
                {isDark ? t('Light') : t('Dark')}
              </TooltipContent>
            </Tooltip>

            <DropdownMenu modal={false}>
              <DropdownMenuTrigger
                render={
                  <button
                    type='button'
                    className='insights-account-trigger'
                    aria-label={t('Account menu')}
                  />
                }
              >
                <span className='insights-account-avatar'>{initial}</span>
                <span className='insights-account-name'>{identity}</span>
                <ChevronDown aria-hidden='true' className='size-3.5 shrink-0' />
              </DropdownMenuTrigger>
              <DropdownMenuContent align='end' className='w-64'>
                <DropdownMenuGroup>
                  <DropdownMenuLabel className='py-2'>
                    <span className='text-foreground block truncate text-sm font-medium'>
                      {identity}
                    </span>
                    <span className='text-muted-foreground mt-0.5 block text-xs font-normal'>
                      {isAdmin ? t('Admin') : t('Insights Viewer')}
                      {verified && timezone ? ` · ${timezone}` : ''}
                    </span>
                  </DropdownMenuLabel>
                </DropdownMenuGroup>
                <DropdownMenuSeparator />
                <DropdownMenuCheckboxItem
                  checked={autoRefresh}
                  onCheckedChange={(checked) => setAutoRefresh(Boolean(checked))}
                >
                  {t('Auto-refresh every 60 seconds')}
                </DropdownMenuCheckboxItem>
                {verified && updatedAt && (
                  <p className='text-muted-foreground m-0 px-2 pb-1.5 pt-1 text-xs tabular-nums'>
                    <time
                      dateTime={new Date(bootstrap.dataUpdatedAt).toISOString()}
                    >
                      {t('Last updated {{time}}', { time: updatedAt })}
                    </time>
                  </p>
                )}
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  render={
                    <Link
                      to='/dashboard/$section'
                      params={{ section: 'overview' }}
                    />
                  }
                >
                  <ExternalLink aria-hidden='true' />
                  {returnLabel}
                </DropdownMenuItem>
                <DropdownMenuItem
                  variant='destructive'
                  onClick={() => setSignOutOpen(true)}
                >
                  <LogOut aria-hidden='true' />
                  {t('Sign out')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>
      </header>

      <main id='insights-main' className='insights-main'>
        {permission.state === 'error' && (
          <div role='alert' className='insights-panel py-10'>
            <ErrorState
              title={t('Unable to verify Insights access')}
              onRetry={permission.retry}
            />
          </div>
        )}
        {permission.state === 'checking' && (
          <div role='status' className='insights-panel py-10'>
            <LoadingState message={t('Checking Insights access…')} />
          </div>
        )}
        {verified && bootstrap.isError && (
          <div className='insights-panel py-10'>
            <ErrorState onRetry={() => void bootstrap.refetch()} />
          </div>
        )}
        {verified && bootstrap.isPending && (
          <div role='status' className='insights-panel py-10'>
            <LoadingState />
          </div>
        )}
        {bootstrap.data?.can_view_insights === true && (
          <div ref={protectedRegion} hidden={!verified}>
            <PortalContainerContext value={protectedRegion}>
              <InsightsContext
                value={{ bootstrap: bootstrap.data, enabled: verified, scope }}
              >
                {props.children}
              </InsightsContext>
            </PortalContainerContext>
          </div>
        )}
      </main>

      <SignOutDialog open={signOutOpen} onOpenChange={setSignOutOpen} />
    </TooltipProvider>
  )
}
