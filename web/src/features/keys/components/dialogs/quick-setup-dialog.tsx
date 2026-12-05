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
import { Eye, EyeOff } from 'lucide-react'
import { useEffect, useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { MultiSelect } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useStatus } from '@/hooks/use-status'
import { getUserModels } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import { fetchTokenKey } from '../../api'
import {
  AGENT_SETUP_REGISTRY,
  buildAigwSetupCommand,
  buildMaskedAigwSetupCommand,
  detectDefaultSetupOS,
  resolveSetupEndpoints,
  type AgentSetupDefinition,
} from '../../lib/agent-setup-registry'
import type { ApiKey } from '../../types'

type SetupToken = Pick<ApiKey, 'id' | 'model_limits_enabled' | 'model_limits'>

interface QuickSetupDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  token: SetupToken
}

export function QuickSetupDialog(props: QuickSetupDialogProps) {
  const { t } = useTranslation()

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('One-Click Agent Setup')}
      description={t('Copy the command and run it in your terminal.')}
      contentClassName='sm:max-w-2xl'
    >
      {props.open && (
        <QuickSetupSession key={props.token.id} token={props.token} />
      )}
    </Dialog>
  )
}

function QuickSetupSession(props: { token: SetupToken }) {
  const { t } = useTranslation()
  const { status, loading: statusLoading } = useStatus()
  const modelPickerId = useId()
  const tokenId = props.token.id
  const [agentId, setAgentId] = useState<string>(AGENT_SETUP_REGISTRY[0].id)
  const [os, setOS] = useState(detectDefaultSetupOS)
  const [routeUrl, setRouteUrl] = useState('')
  const [selectedModels, setSelectedModels] = useState<string[]>([])
  const [apiKey, setApiKey] = useState('')
  const [keyLoadFailed, setKeyLoadFailed] = useState(false)
  const [keyLoadAttempt, setKeyLoadAttempt] = useState(0)
  const [showKey, setShowKey] = useState(false)

  useEffect(() => {
    let ignore = false
    fetchTokenKey(tokenId)
      .then((result) => {
        if (ignore) return
        const key = result.success ? result.data?.key : undefined
        if (key) {
          setApiKey(key.startsWith('sk-') ? key : `sk-${key}`)
        } else {
          setKeyLoadFailed(true)
        }
      })
      .catch(() => {
        if (!ignore) setKeyLoadFailed(true)
      })
    return () => {
      ignore = true
    }
  }, [tokenId, keyLoadAttempt])

  const agent: AgentSetupDefinition =
    AGENT_SETUP_REGISTRY.find((entry) => entry.id === agentId) ??
    AGENT_SETUP_REGISTRY[0]
  const endpoints = useMemo(() => resolveSetupEndpoints(status), [status])
  const endpoint =
    endpoints.find((route) => route.url === routeUrl) ?? endpoints[0]
  const routeLabel = endpoint.label || endpoint.route
  const modelsQuery = useQuery({
    queryKey: ['user-models'],
    queryFn: async () => requireServerSuccess(await getUserModels()),
    enabled: Boolean(agent.supportsModelPicker),
    staleTime: 0,
  })
  const modelOptions = useMemo(() => {
    const allowed = new Set(
      props.token.model_limits?.split(',').map((model) => model.trim())
    )
    return [...new Set(modelsQuery.data?.data)]
      .filter(
        (model) => !props.token.model_limits_enabled || allowed.has(model)
      )
      .map((model) => ({ label: model, value: model }))
  }, [
    modelsQuery.data,
    props.token.model_limits,
    props.token.model_limits_enabled,
  ])
  const models = agent.supportsModelPicker
    ? selectedModels.filter((model) =>
        modelOptions.some((option) => option.value === model)
      )
    : []

  const commandOptions = {
    siteRoot: endpoint.url,
    apiKey,
    agentId: agent.id,
    os,
    models,
  }
  const command =
    apiKey && !statusLoading ? buildAigwSetupCommand(commandOptions) : ''
  const preview = showKey
    ? command
    : buildMaskedAigwSetupCommand(commandOptions)

  return (
    <div className='space-y-4'>
      <ToggleGroup
        aria-label={t('Agent')}
        variant='outline'
        spacing={2}
        value={[agent.id]}
        onValueChange={([value]) => value && setAgentId(value)}
        className='grid w-full grid-cols-1 sm:grid-cols-3'
      >
        {AGENT_SETUP_REGISTRY.map((entry) => (
          <ToggleGroupItem
            key={entry.id}
            value={entry.id}
            className='data-pressed:border-primary h-auto min-h-11 min-w-0 flex-col items-start justify-start gap-0.5 p-2.5 text-left whitespace-normal'
          >
            <span className='font-semibold'>{t(entry.labelKey)}</span>
            <span className='text-muted-foreground text-xs font-normal'>
              {t(entry.subtitleKey)}
            </span>
          </ToggleGroupItem>
        ))}
      </ToggleGroup>

      <div className='flex flex-wrap items-center gap-2'>
        <ToggleGroup
          aria-label={t('Operating system')}
          variant='outline'
          value={[os]}
          onValueChange={([value]) => {
            if (value === 'unix' || value === 'windows') setOS(value)
          }}
          className='max-w-full'
        >
          <ToggleGroupItem value='unix' className='shrink whitespace-normal'>
            {t('macOS / Linux')}
          </ToggleGroupItem>
          <ToggleGroupItem value='windows' className='shrink whitespace-normal'>
            {t('Windows PowerShell')}
          </ToggleGroupItem>
        </ToggleGroup>
        {endpoints.length > 1 ? (
          <Select
            value={endpoint.url}
            onValueChange={(value) => value && setRouteUrl(value)}
          >
            <SelectTrigger aria-label={t('Route')} className='max-w-full'>
              <SelectValue>
                <span className='truncate'>{routeLabel || endpoint.url}</span>
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {endpoints.map((route) => (
                <SelectItem key={route.url} value={route.url}>
                  <span className='min-w-0 wrap-anywhere'>
                    {route.label || route.route
                      ? `${route.label || route.route} · ${route.url}`
                      : route.url}
                  </span>
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <Badge
            variant='outline'
            className='h-auto max-w-full font-mono wrap-anywhere whitespace-normal'
          >
            {endpoint.url}
          </Badge>
        )}
      </div>

      {agent.supportsModelPicker && (
        <div className='space-y-1.5'>
          <Label htmlFor={modelPickerId}>{t('Select models')}</Label>
          <MultiSelect
            id={modelPickerId}
            options={modelOptions}
            selected={models}
            onChange={setSelectedModels}
            placeholder={t('Select models')}
            maxVisibleChips={3}
            disabled={
              modelsQuery.isPending ||
              modelsQuery.isError ||
              !modelOptions.length
            }
          />
          <p className='text-muted-foreground text-xs' role='status'>
            {modelsQuery.isError && t('Failed to load models')}
            {modelsQuery.isPending && t('Loading...')}
            {modelsQuery.isSuccess &&
              !modelOptions.length &&
              t('No models available')}
            {modelsQuery.isSuccess &&
              modelOptions.length > 0 &&
              t('Leave empty to discover models automatically.')}
          </p>
        </div>
      )}

      <div className='bg-muted/40 space-y-3 rounded-lg border p-3'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <span className='text-sm font-medium'>{t('Terminal command')}</span>
          <div className='flex flex-wrap items-center gap-2'>
            <Button
              size='icon-sm'
              variant='ghost'
              aria-label={showKey ? t('Hide API key') : t('Reveal API key')}
              disabled={!command}
              onClick={() => setShowKey((visible) => !visible)}
            >
              {showKey ? (
                <EyeOff aria-hidden='true' />
              ) : (
                <Eye aria-hidden='true' />
              )}
            </Button>
            <CopyButton
              value={command}
              disabled={!command}
              notify
              variant='default'
              size='sm'
              aria-label={t('Copy Command')}
            >
              {t('Copy Command')}
            </CopyButton>
          </div>
        </div>
        {command && (
          <pre className='bg-background rounded-md border p-3 text-xs leading-relaxed wrap-anywhere whitespace-pre-wrap'>
            <code>{preview}</code>
          </pre>
        )}
        {keyLoadFailed && (
          <div className='flex flex-wrap items-center gap-2'>
            <p className='text-destructive text-sm' role='alert'>
              {t('Could not load the API key.')}
            </p>
            <Button
              size='sm'
              variant='outline'
              onClick={() => {
                setKeyLoadFailed(false)
                setKeyLoadAttempt((attempt) => attempt + 1)
              }}
            >
              {t('Retry')}
            </Button>
          </div>
        )}
        {!command && !keyLoadFailed && (
          <p className='text-muted-foreground text-sm' role='status'>
            {t('Loading...')}
          </p>
        )}
      </div>

      <ul className='text-muted-foreground list-disc space-y-1 ps-4 text-xs leading-relaxed'>
        <li>{t('Existing configuration is backed up to .aigw-backup-*.')}</li>
        <li>
          {t(
            'Setup checks live API connectivity (--verify) and runs codex doctor for Codex.'
          )}
        </li>
        <li>
          {t(
            'Preview with --dry-run. To roll back, use --list-backups and --restore.'
          )}
        </li>
      </ul>
    </div>
  )
}
