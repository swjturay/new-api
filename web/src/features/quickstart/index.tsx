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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate, useSearch } from '@tanstack/react-router'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { PublicLayout } from '@/components/layout'
import { PageTransition } from '@/components/page-transition'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import {
  createApiKey,
  fetchTokenKey,
  getApiKeys,
  getTokenAutoGroups,
} from '@/features/keys/api'
import { API_KEY_STATUS } from '@/features/keys/constants'
import {
  detectDefaultSetupOS,
  resolveSetupEndpoints,
  type SetupOS,
} from '@/features/keys/lib/agent-setup-registry'
import type { ApiKey } from '@/features/keys/types'
import { useStatus } from '@/hooks/use-status'
import { getUserGroups, getUserModels } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getQuickstartConfig } from './api'
import { detectQuickstartOS } from './catalog-helpers'
import { FaqSection } from './components/faq-section'
import { StepConfigure } from './components/step-configure'
import { StepInstall } from './components/step-install'
import { StepStart } from './components/step-start'
import { TelemetryOnlySection } from './components/telemetry-only-section'
import type { QuickstartOS } from './types'

type QuickstartMode = 'gateway' | 'telemetry'

export function Quickstart() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const search = useSearch({ from: '/quickstart/' })
  const { status } = useStatus()

  const [mode, setMode] = useState<QuickstartMode>(() =>
    search.mode === 'telemetry' ? 'telemetry' : 'gateway'
  )
  const [selectedAgentId, setSelectedAgentId] = useState<string>(
    () => search.agent || 'codex'
  )
  const [selectedFormId, setSelectedFormId] = useState<string>('')
  const [selectedOS, setSelectedOS] = useState<QuickstartOS>(detectQuickstartOS)
  const [inlineShellOS, setInlineShellOS] = useState<SetupOS>(
    detectDefaultSetupOS
  )
  const [selectedTokenId, setSelectedTokenId] = useState<number | null>(null)
  const [resolvedApiKey, setResolvedApiKey] = useState<string>('')
  const [keyLoading, setKeyLoading] = useState(false)
  const [keyLoadFailed, setKeyLoadFailed] = useState(false)
  const [keyLoadAttempt, setKeyLoadAttempt] = useState(0)
  const [showKey, setShowKey] = useState(false)
  const [creatingToken, setCreatingToken] = useState(false)
  const [selectedModels, setSelectedModels] = useState<string[]>([])

  const configQuery = useQuery({
    queryKey: ['quickstart', 'config'],
    queryFn: async () => {
      const res = requireServerSuccess(await getQuickstartConfig())
      return res.data
    },
    staleTime: 5 * 60 * 1000,
  })

  const tokensQuery = useQuery({
    queryKey: ['quickstart', 'api-keys'],
    queryFn: async () => {
      const res = await getApiKeys({ p: 1, size: 50 })
      const items = res.success ? (res.data?.items ?? []) : []
      return items.filter((item) => item.status === API_KEY_STATUS.ENABLED)
    },
    staleTime: 30 * 1000,
  })

  const modelsQuery = useQuery({
    queryKey: ['quickstart', 'user-models'],
    queryFn: async () => {
      const res = requireServerSuccess(await getUserModels())
      return res.success ? (res.data ?? []) : []
    },
    staleTime: 5 * 60 * 1000,
  })

  const catalog = configQuery.data
  const agents = useMemo(() => catalog?.agents ?? [], [catalog?.agents])

  // Sync URL ?mode=... when navigating directly to /quickstart?mode=telemetry
  useEffect(() => {
    setMode(search.mode === 'telemetry' ? 'telemetry' : 'gateway')
  }, [search.mode])

  // Sync URL ?agent=... when navigating from homepage cards
  useEffect(() => {
    if (search.agent && agents.some((item) => item.id === search.agent)) {
      setSelectedAgentId(search.agent)
      setSelectedFormId('')
    }
  }, [search.agent, agents])

  const selectedAgent = useMemo(() => {
    if (agents.length === 0) return null
    return agents.find((item) => item.id === selectedAgentId) ?? agents[0]
  }, [agents, selectedAgentId])

  const selectedForm = useMemo(() => {
    if (!selectedAgent || selectedAgent.forms.length === 0) return null
    return (
      selectedAgent.forms.find((item) => item.id === selectedFormId) ??
      selectedAgent.forms[0]
    )
  }, [selectedAgent, selectedFormId])

  const tokens = useMemo<ApiKey[]>(
    () => tokensQuery.data ?? [],
    [tokensQuery.data]
  )

  const selectedToken = useMemo<ApiKey | null>(() => {
    if (tokens.length === 0) return null
    if (selectedTokenId != null) {
      const found = tokens.find((item) => item.id === selectedTokenId)
      if (found) return found
    }
    return tokens[0]
  }, [tokens, selectedTokenId])

  useEffect(() => {
    const tokenId = selectedToken?.id
    if (!tokenId) {
      setResolvedApiKey('')
      setKeyLoading(false)
      setKeyLoadFailed(false)
      return
    }

    let ignore = false
    const loadKey = async () => {
      setKeyLoading(true)
      setKeyLoadFailed(false)
      setResolvedApiKey('')
      try {
        const result = await fetchTokenKey(tokenId)
        if (ignore) return
        const key = result.success ? result.data?.key : undefined
        if (key) {
          setResolvedApiKey(key.startsWith('sk-') ? key : `sk-${key}`)
        } else {
          setKeyLoadFailed(true)
        }
      } catch {
        if (!ignore) setKeyLoadFailed(true)
      } finally {
        if (!ignore) setKeyLoading(false)
      }
    }
    void loadKey()

    return () => {
      ignore = true
    }
  }, [selectedToken?.id, keyLoadAttempt])

  const endpoints = useMemo(() => resolveSetupEndpoints(status), [status])
  const siteRoot = endpoints[0]?.url || (typeof window !== 'undefined' ? window.location.origin : '')

  const handleSelectMode = useCallback(
    (nextMode: QuickstartMode) => {
      setMode(nextMode)
      navigate({
        to: '/quickstart',
        search:
          nextMode === 'telemetry'
            ? { mode: 'telemetry' }
            : { agent: selectedAgentId },
        replace: true,
      })
    },
    [navigate, selectedAgentId]
  )

  const handleSelectAgent = useCallback(
    (agentId: string) => {
      setSelectedAgentId(agentId)
      setSelectedFormId('')
      navigate({
        to: '/quickstart',
        search: { agent: agentId },
        replace: true,
      })
    },
    [navigate]
  )

  const handleSelectOS = useCallback((os: QuickstartOS) => {
    setSelectedOS(os)
    setInlineShellOS(os === 'windows' ? 'windows' : 'unix')
  }, [])

  const handleCreateToken = useCallback(async () => {
    if (creatingToken) return
    setCreatingToken(true)
    try {
      let targetGroup = ''
      if (status?.default_use_auto_group === true) {
        try {
          const [groupsRes, autoGroupsRes] = await Promise.all([
            queryClient.ensureQueryData({
              queryKey: ['quickstart', 'user-groups'],
              queryFn: async () => requireServerSuccess(await getUserGroups()),
              staleTime: 5 * 60 * 1000,
            }),
            queryClient.ensureQueryData({
              queryKey: ['quickstart', 'token-auto-groups'],
              queryFn: async () =>
                requireServerSuccess(await getTokenAutoGroups()),
              staleTime: 5 * 60 * 1000,
            }),
          ])
          const groupKeys = Object.keys(groupsRes?.data ?? {})
          const available = new Set(groupKeys.filter((group) => group !== 'auto'))
          const hasGlobalAuto = (autoGroupsRes?.data?.groups ?? []).some((group) =>
            available.has(group)
          )
          if (groupKeys.includes('auto') && hasGlobalAuto) {
            targetGroup = 'auto'
          }
        } catch {
          // Fall back to empty group if group metadata lookup fails
        }
      }
      const suffix = Math.random().toString(36).slice(2, 6)
      const result = await createApiKey({
        name: `quickstart-${suffix}`,
        remain_quota: 0,
        expired_time: -1,
        unlimited_quota: true,
        model_limits_enabled: false,
        model_limits: '',
        allow_ips: '',
        allow_user_quota_query: true,
        group: targetGroup,
        auto_groups: [],
        cross_group_retry: false,
      })
      if (!result.success) {
        handleServerError(result, t('Failed to create API Key'))
        return
      }
      toast.success(t('Personal API Key created and selected'))
      const createdId = result.data?.id
      await queryClient.invalidateQueries({
        queryKey: ['quickstart', 'api-keys'],
      })
      if (createdId) {
        setSelectedTokenId(createdId)
      }
    } catch (error) {
      handleServerError(error, t('Failed to create API Key'))
    } finally {
      setCreatingToken(false)
    }
  }, [creatingToken, queryClient, status?.default_use_auto_group, t])

  let effectiveShellOS: SetupOS = inlineShellOS
  if (selectedForm?.needs_os) {
    effectiveShellOS = selectedOS === 'windows' ? 'windows' : 'unix'
  }

  const showInlineShellToggle = Boolean(
    selectedAgent &&
      selectedForm &&
      ((selectedAgent.config_mode === 'one_click' && !selectedForm.needs_os) ||
        selectedAgent.config_mode === 'env')
  )

  const renderBody = () => {
    if (mode === 'telemetry') {
      return (
        <TelemetryOnlySection
          siteRoot={siteRoot}
          tokens={tokens}
          tokensLoading={tokensQuery.isLoading}
          selectedToken={selectedToken}
          resolvedApiKey={resolvedApiKey}
          keyLoading={keyLoading}
          keyLoadFailed={keyLoadFailed}
          showKey={showKey}
          creatingToken={creatingToken}
          shellOS={inlineShellOS}
          onSelectToken={setSelectedTokenId}
          onCreateToken={handleCreateToken}
          onToggleShowKey={() => setShowKey((prev) => !prev)}
          onRetryKey={() => setKeyLoadAttempt((prev) => prev + 1)}
          onChangeShellOS={setInlineShellOS}
        />
      )
    }

    if (configQuery.isLoading) {
      return (
        <div className='space-y-5'>
          <Skeleton className='h-64 w-full rounded-2xl' />
          <Skeleton className='h-56 w-full rounded-2xl' />
          <Skeleton className='h-52 w-full rounded-2xl' />
        </div>
      )
    }

    if (!catalog || !selectedAgent || !selectedForm) {
      return (
        <div className='bg-card text-muted-foreground rounded-2xl border p-8 text-center text-sm'>
          {t(
            'Unable to load quickstart configuration. Please refresh and try again.'
          )}
        </div>
      )
    }

    return (
      <>
        <StepInstall
          agents={agents}
          selectedAgent={selectedAgent}
          selectedForm={selectedForm}
          selectedOS={selectedOS}
          onSelectAgent={handleSelectAgent}
          onSelectForm={setSelectedFormId}
          onSelectOS={handleSelectOS}
        />

        <StepConfigure
          agent={selectedAgent}
          form={selectedForm}
          siteRoot={siteRoot}
          tokens={tokens}
          tokensLoading={tokensQuery.isLoading}
          selectedToken={selectedToken}
          resolvedApiKey={resolvedApiKey}
          keyLoading={keyLoading}
          keyLoadFailed={keyLoadFailed}
          showKey={showKey}
          creatingToken={creatingToken}
          effectiveShellOS={effectiveShellOS}
          showInlineShellToggle={showInlineShellToggle}
          availableModels={modelsQuery.data ?? []}
          selectedModels={selectedModels}
          onSelectToken={setSelectedTokenId}
          onCreateToken={handleCreateToken}
          onToggleShowKey={() => setShowKey((prev) => !prev)}
          onRetryKey={() => setKeyLoadAttempt((prev) => prev + 1)}
          onChangeShellOS={setInlineShellOS}
          onChangeSelectedModels={setSelectedModels}
        />

        <StepStart
          agent={selectedAgent}
          form={selectedForm}
          availableModels={modelsQuery.data ?? []}
          modelsLoading={modelsQuery.isLoading}
          tips={catalog.tips}
        />

        <FaqSection faqs={catalog.faqs} />
      </>
    )
  }

  return (
    <PublicLayout showMainContainer={false}>
      <PageTransition className='mx-auto w-full max-w-[980px] space-y-5 px-4 pt-20 pb-16 sm:px-6'>
        {/* Compact native New API page header */}
        <div className='flex flex-wrap items-end justify-between gap-3 pb-1'>
          <div className='space-y-1.5'>
            <div className='flex flex-wrap items-center gap-3'>
              <h1 className='text-foreground text-2xl font-bold tracking-tight'>
                {t('Quickstart')}
              </h1>
              <div
                role='tablist'
                aria-label={t('Quickstart mode')}
                className='bg-muted/60 inline-flex items-center rounded-lg border p-0.5'
              >
                <button
                  type='button'
                  role='tab'
                  aria-selected={mode === 'gateway'}
                  onClick={() => handleSelectMode('gateway')}
                  className={
                    mode === 'gateway'
                      ? 'bg-background text-foreground rounded-md px-3 py-1 text-xs font-semibold shadow-xs transition-all'
                      : 'text-muted-foreground hover:text-foreground rounded-md px-3 py-1 text-xs font-medium transition-all'
                  }
                >
                  {t('Gateway Setup')}
                </button>
                <button
                  type='button'
                  role='tab'
                  aria-selected={mode === 'telemetry'}
                  onClick={() => handleSelectMode('telemetry')}
                  className={
                    mode === 'telemetry'
                      ? 'bg-background text-foreground rounded-md px-3 py-1 text-xs font-semibold shadow-xs transition-all'
                      : 'text-muted-foreground hover:text-foreground rounded-md px-3 py-1 text-xs font-medium transition-all'
                  }
                >
                  {t('Usage Telemetry Only')}
                </button>
              </div>
            </div>
            <p className='text-muted-foreground text-sm'>
              {mode === 'telemetry'
                ? t(
                    'Use your own Antigravity or Codex account directly and report token usage metadata only via OTel.'
                  )
                : t(
                    'Choose an Agent client, install it via official sources, and configure your gateway in 3 steps.'
                  )}
            </p>
          </div>
          {siteRoot && (
            <Badge variant='outline' className='gap-1.5 px-3 py-1 font-normal'>
              <span className='text-muted-foreground'>
                {mode === 'telemetry' ? t('OTel Endpoint') : t('Gateway')}:
              </span>
              <code className='text-foreground font-mono text-xs'>
                {mode === 'telemetry'
                  ? `${siteRoot}/otel/v1/logs`
                  : `${siteRoot}/v1`}
              </code>
            </Badge>
          )}
        </div>

        {renderBody()}
      </PageTransition>
    </PublicLayout>
  )
}
