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
import { RefreshCw, ShieldAlert } from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { Main } from '@/components/layout/components/main'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { PortalContainerContext } from '@/components/ui/portal-container'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import { useAuthStore } from '@/stores/auth-store'

import { selectCanViewInsights } from '../access'
import {
  clearInsightsQueries,
  INSIGHTS_QUERY_KEY,
  insightsBootstrap,
} from '../api'
import { InsightsContext } from './insights-context'
import { useInsightsPermission } from './use-insights-permission'

const tabs = [
  { to: '/insights/departments', labelKey: 'Department Data' },
  { to: '/insights/costs', labelKey: 'Cost Data' },
] as const

export function InsightsShell(props: { children: ReactNode }) {
  const identity = useAuthStore(
    (state) => `${state.auth.user?.id}:${state.auth.session?.sid}`
  )
  return (
    <InsightsAccessLayout key={identity}>{props.children}</InsightsAccessLayout>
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

  return (
    <Main>
      {!canView ? (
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
      ) : (
        <InsightsWorkspace onBootstrapDenied={setBootstrapDenied}>
          {props.children}
        </InsightsWorkspace>
      )}
    </Main>
  )
}

function InsightsWorkspace(props: {
  children: ReactNode
  onBootstrapDenied: (denied: boolean) => void
}) {
  const { onBootstrapDenied } = props
  const [autoRefresh, setAutoRefresh] = useState(true)
  const permission = useInsightsPermission(autoRefresh)
  const scope = useId()
  const { t, i18n } = useTranslation()
  const client = useQueryClient()
  const refreshId = useId()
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

  return (
    <>
      <header className='shrink-0 space-y-4 border-b px-3 pt-3 sm:px-4 sm:pt-5'>
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <div className='flex flex-wrap items-center gap-2'>
            <h1 className='text-xl font-semibold tracking-tight sm:text-2xl'>
              {t('AI Infrastructure Insights')}
            </h1>
            {verified && timezone && (
              <Badge variant='secondary'>{timezone}</Badge>
            )}
          </div>
          <div className='flex flex-wrap items-center gap-x-4 gap-y-2'>
            <div className='flex items-center gap-2'>
              <Switch
                id={refreshId}
                checked={autoRefresh}
                onCheckedChange={setAutoRefresh}
              />
              <Label htmlFor={refreshId}>
                {t('Auto-refresh every 60 seconds')}
              </Label>
            </div>
            <Button
              variant='outline'
              size='sm'
              disabled={!verified || fetching}
              onClick={() =>
                void client.invalidateQueries({ queryKey: INSIGHTS_QUERY_KEY })
              }
            >
              <RefreshCw
                aria-hidden='true'
                className={fetching ? 'motion-safe:animate-spin' : undefined}
              />
              {t('Refresh')}
            </Button>
            {verified && updatedAt && (
              <time
                className='text-muted-foreground text-xs'
                dateTime={new Date(bootstrap.dataUpdatedAt).toISOString()}
              >
                {t('Last updated {{time}}', { time: updatedAt })}
              </time>
            )}
          </div>
        </div>
        <nav
          aria-label={t('AI Infrastructure Insights')}
          className='flex gap-5'
        >
          {tabs.map((tab) => (
            <Link
              key={tab.to}
              to={tab.to}
              className='text-muted-foreground hover:text-foreground aria-[current=page]:border-primary aria-[current=page]:text-foreground border-b-2 border-transparent px-1 pb-3 text-sm font-medium'
            >
              {t(tab.labelKey)}
            </Link>
          ))}
        </nav>
      </header>
      <div className='min-h-0 flex-1 overflow-auto px-3 py-4 sm:px-4'>
        {permission.state === 'error' && (
          <div role='alert'>
            <ErrorState
              title={t('Unable to verify Insights access')}
              onRetry={permission.retry}
            />
          </div>
        )}
        {permission.state === 'checking' && (
          <div role='status'>
            <LoadingState message={t('Checking Insights access…')} />
          </div>
        )}
        {verified && bootstrap.isError && (
          <ErrorState onRetry={() => void bootstrap.refetch()} />
        )}
        {verified && bootstrap.isPending && (
          <div role='status'>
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
      </div>
    </>
  )
}
