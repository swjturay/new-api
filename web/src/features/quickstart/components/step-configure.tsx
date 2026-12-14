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
import { ChevronDown, Eye, EyeOff, KeyRound, Plus } from 'lucide-react'
import { useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { MultiSelect } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  buildAigwSetupCommand,
  buildMaskedAigwSetupCommand,
  type SetupOS,
} from '@/features/keys/lib/agent-setup-registry'
import type { ApiKey } from '@/features/keys/types'

import { formatMaskedSecret } from '../catalog-helpers'
import type { QuickstartAgent, QuickstartAgentForm } from '../types'
import { CodeSnippet } from './code-snippet'

interface StepConfigureProps {
  agent: QuickstartAgent
  form: QuickstartAgentForm
  siteRoot: string
  tokens: ApiKey[]
  tokensLoading: boolean
  selectedToken: ApiKey | null
  resolvedApiKey: string
  keyLoading: boolean
  keyLoadFailed: boolean
  showKey: boolean
  creatingToken: boolean
  effectiveShellOS: SetupOS
  showInlineShellToggle: boolean
  availableModels: string[]
  selectedModels: string[]
  onSelectToken: (tokenId: number) => void
  onCreateToken: () => void
  onToggleShowKey: () => void
  onRetryKey: () => void
  onChangeShellOS: (os: SetupOS) => void
  onChangeSelectedModels: (models: string[]) => void
}

function getManualConfigTarget(agentId: string): string {
  if (agentId === 'codex') return '~/.codex/config.toml'
  if (agentId === 'claude') return '~/.claude/settings.json'
  return '~/.config/opencode/opencode.json'
}

export function StepConfigure(props: StepConfigureProps) {
  const { t } = useTranslation()
  const modelPickerId = useId()
  const [manualOpen, setManualOpen] = useState(false)

  const agent = props.agent
  const displayKey = formatMaskedSecret(props.resolvedApiKey, props.showKey)
  const copyableKey = props.resolvedApiKey || ''
  const hasRealKey = Boolean(props.resolvedApiKey)

  const modelOptions = useMemo(() => {
    const token = props.selectedToken
    const allowed = new Set(
      token?.model_limits?.split(',').map((item) => item.trim())
    )
    return [...new Set(props.availableModels)]
      .filter((model) => !token?.model_limits_enabled || allowed.has(model))
      .map((model) => ({ label: model, value: model }))
  }, [props.availableModels, props.selectedToken])

  const filteredSelectedModels = useMemo(() => {
    if (!agent.supports_model_picker) return []
    return props.selectedModels.filter((model) =>
      modelOptions.some((option) => option.value === model)
    )
  }, [agent.supports_model_picker, modelOptions, props.selectedModels])

  const methodBadgeLabel = useMemo(() => {
    if (agent.config_mode === 'one_click') {
      return t('One-click setup script supported')
    }
    if (agent.config_mode === 'env') {
      return t('Environment variable setup')
    }
    return t('Client settings parameters')
  }, [agent.config_mode, t])

  const inlineShellSwitcher = props.showInlineShellToggle ? (
    <div className='bg-background inline-flex items-center rounded-md border p-0.5'>
      <button
        type='button'
        onClick={() => props.onChangeShellOS('unix')}
        className={
          props.effectiveShellOS === 'unix'
            ? 'bg-primary/15 text-primary rounded px-2 py-0.5 text-[11px] font-semibold'
            : 'text-muted-foreground hover:text-foreground rounded px-2 py-0.5 text-[11px] font-medium'
        }
      >
        macOS / Linux
      </button>
      <button
        type='button'
        onClick={() => props.onChangeShellOS('windows')}
        className={
          props.effectiveShellOS === 'windows'
            ? 'bg-primary/15 text-primary rounded px-2 py-0.5 text-[11px] font-semibold'
            : 'text-muted-foreground hover:text-foreground rounded px-2 py-0.5 text-[11px] font-medium'
        }
      >
        PowerShell
      </button>
    </div>
  ) : null

  const renderConfigBody = () => {
    if (agent.config_mode === 'one_click') {
      const setupAgentId = agent.setup_agent_id || agent.id
      const cmdOptions = {
        siteRoot: props.siteRoot,
        apiKey: copyableKey,
        agentId: setupAgentId,
        os: props.effectiveShellOS,
        models: filteredSelectedModels,
      }
      const realCmd = hasRealKey ? buildAigwSetupCommand(cmdOptions) : ''
      const displayCmd =
        props.showKey && realCmd
          ? realCmd
          : buildMaskedAigwSetupCommand(cmdOptions)

      const targetFile = getManualConfigTarget(setupAgentId)
      const cmdTitle =
        props.effectiveShellOS === 'windows'
          ? t('Windows PowerShell one-click setup command')
          : t('macOS / Linux one-click setup command')

      const primaryModel = props.availableModels[0] || 'gpt-5'
      const manualCodexToml = `model_provider = "aigw"\nmodel = "${primaryModel}"\n\n[model_providers.aigw]\nname = "AI Gateway"\nbase_url = "${props.siteRoot}/v1"\nwire_api = "responses"\nenv_key = "OPENAI_API_KEY"`
      const manualClaudeDisplay = `{\n  "env": {\n    "ANTHROPIC_BASE_URL": "${props.siteRoot}",\n    "ANTHROPIC_AUTH_TOKEN": "${displayKey}"\n  }\n}`
      const manualClaudeCopy = hasRealKey
        ? `{\n  "env": {\n    "ANTHROPIC_BASE_URL": "${props.siteRoot}",\n    "ANTHROPIC_AUTH_TOKEN": "${copyableKey}"\n  }\n}`
        : ''

      return (
        <div className='space-y-3'>
          <div className='text-muted-foreground text-xs'>
            {t(
              'Copy and run the command in your terminal (backs up existing config and writes {{file}} automatically).',
              { file: targetFile }
            )}
          </div>

          <CodeSnippet
            title={cmdTitle}
            displayCode={displayCmd}
            copyValue={realCmd}
            copyDisabled={!hasRealKey}
            headerExtra={inlineShellSwitcher}
          />

          {(setupAgentId === 'codex' || setupAgentId === 'claude') && (
            <Collapsible
              open={manualOpen}
              onOpenChange={setManualOpen}
              className='rounded-xl border'
            >
              <CollapsibleTrigger className='hover:bg-muted/50 flex w-full items-center justify-between px-4 py-2.5 text-left text-xs font-medium transition-colors'>
                <span>
                  {t('View manual configuration reference ({{file}})', {
                    file: targetFile,
                  })}
                </span>
                <ChevronDown
                  className={
                    manualOpen
                      ? 'text-muted-foreground size-4 rotate-180 transition-transform'
                      : 'text-muted-foreground size-4 transition-transform'
                  }
                />
              </CollapsibleTrigger>
              <CollapsibleContent className='border-t px-4 py-3'>
                {setupAgentId === 'codex' ? (
                  <CodeSnippet
                    title='~/.codex/config.toml'
                    displayCode={manualCodexToml}
                  />
                ) : (
                  <CodeSnippet
                    title='~/.claude/settings.json'
                    displayCode={manualClaudeDisplay}
                    copyValue={manualClaudeCopy}
                    copyDisabled={!hasRealKey}
                  />
                )}
              </CollapsibleContent>
            </Collapsible>
          )}
        </div>
      )
    }

    if (agent.config_mode === 'gui') {
      return (
        <div className='space-y-2.5'>
          <div className='text-muted-foreground text-xs'>
            {t(
              'Open {{agent}} custom API / model settings and fill in the following parameters:',
              { agent: agent.name }
            )}
          </div>
          <div className='grid gap-3 md:grid-cols-3'>
            <div className='bg-muted/40 rounded-xl border px-3.5 py-3'>
              <div className='text-muted-foreground text-xs'>
                {t('API Protocol')}
              </div>
              <div className='text-foreground mt-1 text-sm font-semibold'>
                OpenAI Compatible
              </div>
            </div>
            <div className='bg-muted/40 flex items-center justify-between gap-2 rounded-xl border px-3.5 py-3'>
              <div className='min-w-0'>
                <div className='text-muted-foreground text-xs'>Base URL</div>
                <div className='text-primary mt-1 truncate font-mono text-xs font-medium'>
                  {props.siteRoot}/v1
                </div>
              </div>
              <CopyButton
                value={`${props.siteRoot}/v1`}
                notify
                variant='outline'
                size='sm'
                className='bg-background h-7 px-2.5 text-xs'
              >
                <span>{t('Copy')}</span>
              </CopyButton>
            </div>
            <div className='bg-muted/40 flex items-center justify-between gap-2 rounded-xl border px-3.5 py-3'>
              <div className='min-w-0'>
                <div className='text-muted-foreground text-xs'>API Key</div>
                <div className='text-foreground mt-1 truncate font-mono text-xs'>
                  {displayKey}
                </div>
              </div>
              <CopyButton
                value={copyableKey}
                disabled={!hasRealKey}
                notify
                variant='outline'
                size='sm'
                className='bg-background h-7 px-2.5 text-xs'
              >
                <span>{t('Copy')}</span>
              </CopyButton>
            </div>
          </div>
        </div>
      )
    }

    const isWin = props.effectiveShellOS === 'windows'
    const envDisplay = isWin
      ? `$env:OPENAI_BASE_URL = "${props.siteRoot}/v1"\n$env:OPENAI_API_KEY = "${displayKey}"\nnpx @deepseek-ai/dsh web`
      : `export OPENAI_BASE_URL="${props.siteRoot}/v1"\nexport OPENAI_API_KEY="${displayKey}"\nnpx @deepseek-ai/dsh web`
    let envCopy = ''
    if (hasRealKey) {
      envCopy = isWin
        ? `$env:OPENAI_BASE_URL = "${props.siteRoot}/v1"\n$env:OPENAI_API_KEY = "${copyableKey}"\nnpx @deepseek-ai/dsh web`
        : `export OPENAI_BASE_URL="${props.siteRoot}/v1"\nexport OPENAI_API_KEY="${copyableKey}"\nnpx @deepseek-ai/dsh web`
    }

    return (
      <CodeSnippet
        title={t('Configure gateway environment and launch {{agent}}', {
          agent: agent.name,
        })}
        displayCode={envDisplay}
        copyValue={envCopy}
        copyDisabled={!hasRealKey}
        headerExtra={inlineShellSwitcher}
      />
    )
  }

  return (
    <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
      <div className='bg-muted/35 flex flex-wrap items-center justify-between gap-3 border-b px-5 py-4'>
        <div className='flex items-center gap-3'>
          <span className='bg-primary text-primary-foreground flex size-7 shrink-0 items-center justify-center rounded-full text-xs font-bold'>
            2
          </span>
          <div>
            <h2 className='text-foreground text-base font-semibold'>
              {t('Configure {{agent}} for gateway', { agent: agent.name })}
            </h2>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Pick an existing API Key or create one with a single click, then apply the config below.'
              )}
            </p>
          </div>
        </div>
        <Badge
          variant={agent.config_mode === 'one_click' ? 'default' : 'secondary'}
          className='font-medium'
        >
          {methodBadgeLabel}
        </Badge>
      </div>

      <div className='space-y-4 p-5'>
        {/* Token selector row */}
        <div className='space-y-2'>
          <div className='text-muted-foreground text-xs font-medium'>
            {t('Select API Key')}
          </div>

          {props.tokens.length === 0 && !props.tokensLoading ? (
            <div className='bg-muted/40 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3'>
              <div className='flex items-center gap-2.5'>
                <KeyRound className='text-muted-foreground size-4 shrink-0' />
                <span className='text-muted-foreground text-xs'>
                  {t(
                    'You do not have an enabled API Key yet. Create one now to populate your setup command.'
                  )}
                </span>
              </div>
              <Button
                size='sm'
                disabled={props.creatingToken}
                onClick={props.onCreateToken}
              >
                <Plus className='size-3.5' />
                <span>
                  {props.creatingToken
                    ? t('Creating...')
                    : t('Create Personal API Key')}
                </span>
              </Button>
            </div>
          ) : (
            <div className='flex flex-wrap items-center gap-2'>
              <Select
                value={props.selectedToken ? String(props.selectedToken.id) : ''}
                onValueChange={(value) => {
                  if (value) props.onSelectToken(Number(value))
                }}
                disabled={props.tokensLoading || props.tokens.length === 0}
              >
                <SelectTrigger className='min-w-64'>
                  <SelectValue placeholder={t('Select API Key')}>
                    {props.selectedToken
                      ? `${props.selectedToken.name} (${formatMaskedSecret(props.selectedToken.key, false)})`
                      : t('Select API Key')}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {props.tokens.map((token) => (
                    <SelectItem key={token.id} value={String(token.id)}>
                      {token.name} ({formatMaskedSecret(token.key, false)})
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              <Button
                variant='outline'
                size='sm'
                disabled={props.creatingToken}
                onClick={props.onCreateToken}
              >
                <Plus className='size-3.5' />
                <span>
                  {props.creatingToken
                    ? t('Creating...')
                    : t('Create Personal API Key')}
                </span>
              </Button>

              <Button
                variant='ghost'
                size='sm'
                disabled={!hasRealKey}
                onClick={props.onToggleShowKey}
              >
                {props.showKey ? (
                  <EyeOff className='size-3.5' />
                ) : (
                  <Eye className='size-3.5' />
                )}
                <span>
                  {props.showKey ? t('Hide plaintext key') : t('Show plaintext key')}
                </span>
              </Button>

              {props.keyLoadFailed && (
                <Button
                  variant='outline'
                  size='sm'
                  onClick={props.onRetryKey}
                >
                  {t('Retry loading key')}
                </Button>
              )}
              {props.keyLoading && (
                <span className='text-muted-foreground text-xs'>
                  {t('Loading key...')}
                </span>
              )}
            </div>
          )}
        </div>

        {/* OpenCode optional model picker */}
        {agent.supports_model_picker && (
          <div className='bg-muted/40 space-y-2 rounded-xl border p-3.5'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <label
                htmlFor={modelPickerId}
                className='text-foreground text-xs font-medium'
              >
                {t(
                  'Optional: select specific models for OpenCode (leave empty to fetch all available models)'
                )}
              </label>
              {filteredSelectedModels.length > 0 && (
                <Button
                  variant='ghost'
                  size='sm'
                  className='h-6 px-2 text-xs'
                  onClick={() => props.onChangeSelectedModels([])}
                >
                  {t('Clear')}
                </Button>
              )}
            </div>
            <MultiSelect
              id={modelPickerId}
              options={modelOptions}
              selected={filteredSelectedModels}
              onChange={props.onChangeSelectedModels}
              placeholder={t('Select models')}
              maxVisibleChips={4}
              disabled={modelOptions.length === 0}
            />
          </div>
        )}

        {/* Dynamic Config Output */}
        {renderConfigBody()}
      </div>
    </section>
  )
}
