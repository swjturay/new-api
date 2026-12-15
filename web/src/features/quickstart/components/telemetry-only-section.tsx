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
  Activity,
  ChevronDown,
  Eye,
  EyeOff,
  History,
  KeyRound,
  Plus,
  PowerOff,
  ShieldCheck,
  Sparkles,
  Terminal,
} from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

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
  buildAigwOtelBackfillCommand,
  buildAigwOtelDisableCommand,
  buildAigwOtelSetupCommand,
  buildMaskedAigwOtelSetupCommand,
  type OtelAgentId,
  type SetupOS,
} from '@/features/keys/lib/agent-setup-registry'
import type { ApiKey } from '@/features/keys/types'
import { cn } from '@/lib/utils'

import { formatMaskedSecret } from '../catalog-helpers'
import { CodeSnippet } from './code-snippet'

interface TelemetryOnlySectionProps {
  siteRoot: string
  tokens: ApiKey[]
  tokensLoading: boolean
  selectedToken: ApiKey | null
  resolvedApiKey: string
  keyLoading: boolean
  keyLoadFailed: boolean
  showKey: boolean
  creatingToken: boolean
  shellOS: SetupOS
  onSelectToken: (tokenId: number) => void
  onCreateToken: () => void
  onToggleShowKey: () => void
  onRetryKey: () => void
  onChangeShellOS: (os: SetupOS) => void
}

interface TelemetryClientOption {
  id: OtelAgentId
  nameKey: string
  subtitleKey: string
  badgeKey: string
}

// Antigravity is intentionally first and selected by default.
const TELEMETRY_CLIENTS: readonly TelemetryClientOption[] = [
  {
    id: 'antigravity-otel',
    nameKey: 'Antigravity (App / CLI / IDE / ACP)',
    subtitleKey:
      'Installs the shared Stop Hook plugin for Antigravity App, CLI (agy), IDE, and ACP clients (including T3 Code) to report token counts incrementally without changing model routing.',
    badgeKey: 'Stop Hook Plugin',
  },
  {
    id: 'codex-otel',
    nameKey: 'Codex (Personal Account)',
    subtitleKey:
      'Merges only the [otel] section into ~/.codex/config.toml while keeping your personal login and provider untouched.',
    badgeKey: 'OTLP-HTTP Native',
  },
] as const

export function TelemetryOnlySection(props: TelemetryOnlySectionProps) {
  const { t } = useTranslation()
  const [selectedClient, setSelectedClient] =
    useState<OtelAgentId>('antigravity-otel')
  const [backfillOpen, setBackfillOpen] = useState(false)
  const [disableOpen, setDisableOpen] = useState(false)
  const [manualOpen, setManualOpen] = useState(false)

  const displayKey = formatMaskedSecret(props.resolvedApiKey, props.showKey)
  const copyableKey = props.resolvedApiKey || ''
  const hasRealKey = Boolean(props.resolvedApiKey)
  const otelEndpoint = `${props.siteRoot}/otel/v1/logs`

  const setupOptions = {
    siteRoot: props.siteRoot,
    apiKey: copyableKey,
    agentId: selectedClient,
    os: props.shellOS,
  }
  const realEnableCmd = hasRealKey
    ? buildAigwOtelSetupCommand(setupOptions)
    : ''
  const displayEnableCmd =
    props.showKey && realEnableCmd
      ? realEnableCmd
      : buildMaskedAigwOtelSetupCommand(setupOptions)

  const backfillCmd = buildAigwOtelBackfillCommand({
    siteRoot: props.siteRoot,
    agentId: selectedClient,
    os: props.shellOS,
  })

  const disableCmd = buildAigwOtelDisableCommand({
    siteRoot: props.siteRoot,
    agentId: selectedClient,
    os: props.shellOS,
  })

  const isAntigravity = selectedClient === 'antigravity-otel'
  const cmdTitle =
    props.shellOS === 'windows'
      ? t('Windows PowerShell one-click telemetry setup command')
      : t('macOS / Linux one-click telemetry setup command')

  const backfillCmdTitle =
    props.shellOS === 'windows'
      ? t('Windows PowerShell historical usage backfill command')
      : t('macOS / Linux historical usage backfill command')

  const disableCmdTitle =
    props.shellOS === 'windows'
      ? t('Windows PowerShell one-click disable command')
      : t('macOS / Linux one-click disable command')

  const manualAntigravityDisplay = `{\n  "endpoint": "${otelEndpoint}",\n  "api_key": "${displayKey}"\n}`
  const manualAntigravityCopy = hasRealKey
    ? `{\n  "endpoint": "${otelEndpoint}",\n  "api_key": "${copyableKey}"\n}`
    : ''

  const manualCodexDisplay = `[otel]\nlog_user_prompt = false\n\n[otel.exporter.otlp-http]\nendpoint = "${otelEndpoint}"\nprotocol = "json"\nheaders = { Authorization = "Bearer ${displayKey}" }`
  const manualCodexCopy = hasRealKey
    ? `[otel]\nlog_user_prompt = false\n\n[otel.exporter.otlp-http]\nendpoint = "${otelEndpoint}"\nprotocol = "json"\nheaders = { Authorization = "Bearer ${copyableKey}" }`
    : ''

  const shellSwitcher = (
    <div className='bg-background inline-flex items-center rounded-md border p-0.5'>
      <button
        type='button'
        onClick={() => props.onChangeShellOS('unix')}
        className={
          props.shellOS === 'unix'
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
          props.shellOS === 'windows'
            ? 'bg-primary/15 text-primary rounded px-2 py-0.5 text-[11px] font-semibold'
            : 'text-muted-foreground hover:text-foreground rounded px-2 py-0.5 text-[11px] font-medium'
        }
      >
        PowerShell
      </button>
    </div>
  )

  return (
    <div className='space-y-5'>
      {/* Client selector card */}
      <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
        <div className='bg-muted/35 flex flex-wrap items-center justify-between gap-3 border-b px-5 py-4'>
          <div className='flex items-center gap-3'>
            <span className='bg-primary/15 text-primary flex size-7 shrink-0 items-center justify-center rounded-full'>
              <Activity className='size-4' />
            </span>
            <div>
              <h2 className='text-foreground text-base font-semibold'>
                {t('Choose client for usage telemetry')}
              </h2>
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Keep using your own account directly; only token usage metadata is reported for team dashboards.'
                )}
              </p>
            </div>
          </div>
          <Badge variant='secondary' className='font-medium'>
            {t('Telemetry Only · No Traffic Routing')}
          </Badge>
        </div>

        <div className='grid gap-3 p-5 sm:grid-cols-2'>
          {TELEMETRY_CLIENTS.map((client) => {
            const active = selectedClient === client.id
            const Icon =
              client.id === 'antigravity-otel' ? Sparkles : Terminal
            return (
              <button
                key={client.id}
                type='button'
                onClick={() => setSelectedClient(client.id)}
                className={cn(
                  'flex flex-col items-start gap-2 rounded-xl border p-4 text-left transition-all',
                  active
                    ? 'border-primary bg-primary/5 ring-primary/20 ring-2'
                    : 'border-border bg-muted/20 hover:bg-muted/40'
                )}
              >
                <div className='flex w-full items-center justify-between gap-2'>
                  <div className='flex items-center gap-2'>
                    <Icon
                      className={cn(
                        'size-4 shrink-0',
                        active ? 'text-primary' : 'text-muted-foreground'
                      )}
                    />
                    <span className='text-foreground text-sm font-semibold'>
                      {t(client.nameKey)}
                    </span>
                  </div>
                  <Badge
                    variant={active ? 'default' : 'outline'}
                    className='text-[11px] font-medium'
                  >
                    {t(client.badgeKey)}
                  </Badge>
                </div>
                <p className='text-muted-foreground text-xs leading-relaxed'>
                  {t(client.subtitleKey)}
                </p>
              </button>
            )
          })}
        </div>
      </section>

      {/* One-click setup & disable card */}
      <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
        <div className='bg-muted/35 flex flex-wrap items-center justify-between gap-3 border-b px-5 py-4'>
          <div>
            <h2 className='text-foreground text-base font-semibold'>
              {isAntigravity
                ? t('Enable Antigravity (App / CLI / IDE / ACP) usage telemetry')
                : t('Enable Codex (Personal Account) usage telemetry')}
            </h2>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Select an API Key for identity attribution (no balance is deducted), then run the one-click command.'
              )}
            </p>
          </div>
          <Badge variant='default' className='font-medium'>
            {t('One-click setup script supported')}
          </Badge>
        </div>

        <div className='space-y-4 p-5'>
          {/* Token selector row */}
          <div className='space-y-2'>
            <div className='text-muted-foreground text-xs font-medium'>
              {t('Select API Key (used only for user attribution)')}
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
                  value={
                    props.selectedToken ? String(props.selectedToken.id) : ''
                  }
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
                    {props.showKey
                      ? t('Hide plaintext key')
                      : t('Show plaintext key')}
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

          {/* Enable command */}
          <div className='space-y-2.5'>
            <div className='text-muted-foreground text-xs'>
              {isAntigravity
                ? t(
                    'Installs the shared plugin under ~/.gemini/config/plugins/ai-gateway-telemetry/ (and syncs it to any T3 Code Antigravity ACP profiles) plus ~/.aigw/telemetry.json, then runs an OTel connectivity check.'
                  )
                : t(
                    'Backs up ~/.codex/config.toml and merges only [otel] settings without changing model_provider, model, or auth.json.'
                  )}
            </div>

            <CodeSnippet
              title={cmdTitle}
              displayCode={displayEnableCmd}
              copyValue={realEnableCmd}
              copyDisabled={!hasRealKey}
              headerExtra={shellSwitcher}
            />

            {isAntigravity && (
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Tip: Antigravity App, CLI (agy), IDE, and ACP clients (including T3 Code) load this plugin automatically on new sessions. If already open, restart once (or run agy plugin list / /hooks to verify the Stop Hook).'
                )}
              </p>
            )}
          </div>

          {/* Backfill historical usage collapsible */}
          <Collapsible
            open={backfillOpen}
            onOpenChange={setBackfillOpen}
            className='rounded-xl border'
          >
            <CollapsibleTrigger className='hover:bg-muted/50 flex w-full items-center justify-between px-4 py-2.5 text-left text-xs font-medium transition-colors'>
              <span className='flex items-center gap-2'>
                <History className='text-muted-foreground size-3.5' />
                <span>{t('Backfill local historical usage (optional)')}</span>
              </span>
              <ChevronDown
                className={
                  backfillOpen
                    ? 'text-muted-foreground size-4 rotate-180 transition-transform'
                    : 'text-muted-foreground size-4 transition-transform'
                }
              />
            </CollapsibleTrigger>
            <CollapsibleContent className='space-y-2.5 border-t px-4 py-3'>
              <p className='text-muted-foreground text-xs leading-relaxed'>
                {isAntigravity
                  ? t(
                      'Scans all local Antigravity App, CLI, IDE, ACP (~/.gemini/antigravity{,-cli,-ide,-acp}/brain/), and T3 Code ACP (~/.t3/userdata/providers/antigravity/*/antigravity-acp/brain/) transcript.jsonl files (including archived conversations) and uploads them by original timestamps using ~/.aigw/telemetry.json. Safe to re-run (idempotent, zero balance deduction).'
                    )
                  : t(
                      'Scans all local ~/.codex/sessions/ and ~/.codex/archived_sessions/ JSONL files (including archived conversations) and uploads them by original timestamps using your configured [otel] settings. Automatically deduplicates against gateway logs and live OTel events.'
                    )}
              </p>
              <CodeSnippet
                title={backfillCmdTitle}
                displayCode={backfillCmd}
                headerExtra={shellSwitcher}
              />
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Tip: Run the enable command above first, then run this backfill command. Append --dry-run to preview local conversation and record counts without uploading.'
                )}
              </p>
            </CollapsibleContent>
          </Collapsible>

          {/* Disable command collapsible */}
          <Collapsible
            open={disableOpen}
            onOpenChange={setDisableOpen}
            className='rounded-xl border'
          >
            <CollapsibleTrigger className='hover:bg-muted/50 flex w-full items-center justify-between px-4 py-2.5 text-left text-xs font-medium transition-colors'>
              <span className='flex items-center gap-2'>
                <PowerOff className='text-muted-foreground size-3.5' />
                <span>{t('Disable / uninstall usage telemetry (--disable)')}</span>
              </span>
              <ChevronDown
                className={
                  disableOpen
                    ? 'text-muted-foreground size-4 rotate-180 transition-transform'
                    : 'text-muted-foreground size-4 transition-transform'
                }
              />
            </CollapsibleTrigger>
            <CollapsibleContent className='space-y-2.5 border-t px-4 py-3'>
              <p className='text-muted-foreground text-xs'>
                {isAntigravity
                  ? t(
                      'Removes ~/.gemini/config/plugins/ai-gateway-telemetry/ and ~/.aigw/telemetry.json. No API Key is required.'
                    )
                  : t(
                      'Creates a backup of ~/.codex/config.toml and removes only the [otel] section. Your personal Codex settings remain intact.'
                    )}
              </p>
              <CodeSnippet
                title={disableCmdTitle}
                displayCode={disableCmd}
                headerExtra={shellSwitcher}
              />
            </CollapsibleContent>
          </Collapsible>

          {/* Manual reference collapsible */}
          <Collapsible
            open={manualOpen}
            onOpenChange={setManualOpen}
            className='rounded-xl border'
          >
            <CollapsibleTrigger className='hover:bg-muted/50 flex w-full items-center justify-between px-4 py-2.5 text-left text-xs font-medium transition-colors'>
              <span>
                {isAntigravity
                  ? t(
                      'View manual configuration reference (~/.aigw/telemetry.json)'
                    )
                  : t(
                      'View manual configuration reference (~/.codex/config.toml [otel])'
                    )}
              </span>
              <ChevronDown
                className={
                  manualOpen
                    ? 'text-muted-foreground size-4 rotate-180 transition-transform'
                    : 'text-muted-foreground size-4 transition-transform'
                }
              />
            </CollapsibleTrigger>
            <CollapsibleContent className='space-y-2.5 border-t px-4 py-3'>
              {isAntigravity ? (
                <>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'The one-click command above automatically installs the Stop Hook plugin under ~/.gemini/config/plugins/ai-gateway-telemetry/ and writes the credentials file below:'
                    )}
                  </p>
                  <CodeSnippet
                    title='~/.aigw/telemetry.json'
                    displayCode={manualAntigravityDisplay}
                    copyValue={manualAntigravityCopy}
                    copyDisabled={!hasRealKey}
                  />
                </>
              ) : (
                <CodeSnippet
                  title='~/.codex/config.toml ([otel])'
                  displayCode={manualCodexDisplay}
                  copyValue={manualCodexCopy}
                  copyDisabled={!hasRealKey}
                />
              )}
            </CollapsibleContent>
          </Collapsible>
        </div>
      </section>

      {/* Privacy & billing guarantees */}
      <section className='bg-card rounded-2xl border p-5 shadow-xs'>
        <div className='mb-3 flex items-center gap-2'>
          <ShieldCheck className='text-primary size-4' />
          <h3 className='text-foreground text-sm font-semibold'>
            {t('Privacy & Billing Guarantees')}
          </h3>
        </div>
        <div className='grid gap-3 md:grid-cols-3'>
          <div className='bg-muted/35 rounded-xl border px-3.5 py-3'>
            <div className='text-foreground text-xs font-semibold'>
              {t('Zero Balance Deduction')}
            </div>
            <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
              {t(
                'External usage is recorded with an estimated display quota for analytics only and never deducts your gateway balance.'
              )}
            </p>
          </div>
          <div className='bg-muted/35 rounded-xl border px-3.5 py-3'>
            <div className='text-foreground text-xs font-semibold'>
              {t('Metadata Only')}
            </div>
            <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
              {t(
                'Only model names and token counts are reported (log_user_prompt = false). Prompts, thinking text, tool inputs, and code are never uploaded.'
              )}
            </p>
          </div>
          <div className='bg-muted/35 rounded-xl border px-3.5 py-3'>
            <div className='text-foreground text-xs font-semibold'>
              {t('Automatic Deduplication')}
            </div>
            <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
              {t(
                'Requests already routed through this gateway are automatically deduplicated so usage is never counted twice.'
              )}
            </p>
          </div>
        </div>
      </section>
    </div>
  )
}
