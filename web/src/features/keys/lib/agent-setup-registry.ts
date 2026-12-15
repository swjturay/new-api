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
export interface AgentSetupDefinition {
  id: string
  labelKey: string
  subtitleKey: string
  supportsModelPicker?: boolean
}

export const AGENT_SETUP_REGISTRY = [
  { id: 'codex', labelKey: 'Codex', subtitleKey: 'CLI / App / IDE plugins' },
  { id: 'claude', labelKey: 'Claude Code', subtitleKey: 'Anthropic CLI' },
  {
    id: 'opencode',
    labelKey: 'OpenCode',
    subtitleKey: 'Optional model selection',
    supportsModelPicker: true,
  },
] as const satisfies readonly [AgentSetupDefinition, ...AgentSetupDefinition[]]

export type SetupOS = 'unix' | 'windows'

export type OtelAgentId = 'antigravity-otel' | 'codex-otel'

interface SetupEndpoint {
  url: string
  label?: string
  route?: string
  description?: string
  color?: string
}

export function normalizeSetupSiteRoot(url: string): string {
  return url
    .trim()
    .replace(/\/+$/, '')
    .replace(/(?:\/+v1(?:beta)?)+$/, '')
}

export function resolveSetupEndpoints(
  status?: Record<string, unknown> | null
): SetupEndpoint[] {
  if (status?.api_info_enabled && Array.isArray(status.api_info)) {
    const endpoints = new Map<string, SetupEndpoint>()
    for (const route of status.api_info as (SetupEndpoint | null)[]) {
      if (typeof route?.url !== 'string') continue
      const url = normalizeSetupSiteRoot(route.url)
      if (url && !endpoints.has(url)) endpoints.set(url, { ...route, url })
    }
    if (endpoints.size) return [...endpoints.values()]
  }

  const serverAddress =
    typeof status?.server_address === 'string'
      ? normalizeSetupSiteRoot(status.server_address)
      : ''
  return [{ url: serverAddress || window.location.origin }]
}

export function detectDefaultSetupOS(): SetupOS {
  return /\bWindows\b/i.test(navigator.userAgent) ||
    /^Win/i.test(navigator.platform)
    ? 'windows'
    : 'unix'
}

interface AigwSetupCommandOptions {
  siteRoot: string
  apiKey: string
  agentId: AgentSetupDefinition['id']
  os: SetupOS
  models?: readonly string[]
}

function quoteShellArg(value: string, os: SetupOS): string {
  return os === 'windows'
    ? `'${value.replaceAll(/['\u2018\u2019\u201A\u201B]/g, '$&$&')}'`
    : `'${value.replaceAll("'", "'\\''")}'`
}

function buildLauncherCommand(
  siteRoot: string,
  os: SetupOS,
  args: string
): string {
  const quote = (value: string) => quoteShellArg(value, os)
  if (os === 'windows') {
    return `& ([scriptblock]::Create((irm -UseBasicParsing -TimeoutSec 30 ${quote(`${siteRoot}/scripts/aigw-setup.ps1`)}))) ${args}`
  }
  const httpsFlags = /^https:\/\//i.test(siteRoot)
    ? " --proto '=https' --tlsv1.2"
    : ''
  return `curl -fsSL${httpsFlags} --connect-timeout 10 --max-time 60 ${quote(`${siteRoot}/scripts/aigw-setup.sh`)} | sh -s -- ${args}`
}

export function buildAigwSetupCommand(
  options: AigwSetupCommandOptions
): string {
  const siteRoot = normalizeSetupSiteRoot(options.siteRoot)
  const quote = (value: string) => quoteShellArg(value, options.os)
  const modelsFlag = options.models?.length
    ? ` --models=${quote(options.models.join(','))}`
    : ''
  const args = `${quote(siteRoot)} ${quote(options.apiKey)} ${quote(options.agentId)}${modelsFlag} --yes`
  return buildLauncherCommand(siteRoot, options.os, args)
}

export function buildMaskedAigwSetupCommand(
  options: AigwSetupCommandOptions
): string {
  return buildAigwSetupCommand({ ...options, apiKey: 'sk-••••••••' })
}

interface AigwOtelSetupCommandOptions {
  siteRoot: string
  apiKey: string
  agentId: OtelAgentId
  os: SetupOS
}

interface AigwOtelDisableCommandOptions {
  siteRoot: string
  agentId: OtelAgentId
  os: SetupOS
}

export function buildAigwOtelSetupCommand(
  options: AigwOtelSetupCommandOptions
): string {
  return buildAigwSetupCommand(options)
}

export function buildMaskedAigwOtelSetupCommand(
  options: AigwOtelSetupCommandOptions
): string {
  return buildMaskedAigwSetupCommand(options)
}

export function buildAigwOtelDisableCommand(
  options: AigwOtelDisableCommandOptions
): string {
  const siteRoot = normalizeSetupSiteRoot(options.siteRoot)
  const quote = (value: string) => quoteShellArg(value, options.os)
  const args = `${quote(siteRoot)} --agent ${quote(options.agentId)} --disable --yes`
  return buildLauncherCommand(siteRoot, options.os, args)
}

export function buildAigwOtelBackfillCommand(
  options: AigwOtelDisableCommandOptions
): string {
  const siteRoot = normalizeSetupSiteRoot(options.siteRoot)
  const quote = (value: string) => quoteShellArg(value, options.os)
  const args = `${quote(siteRoot)} --agent ${quote(options.agentId)} --backfill --yes`
  return buildLauncherCommand(siteRoot, options.os, args)
}
