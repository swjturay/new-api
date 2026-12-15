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
import { describe, expect, it, vi } from 'vitest'

import {
  AGENT_SETUP_REGISTRY,
  buildAigwOtelBackfillCommand,
  buildAigwOtelDisableCommand,
  buildAigwOtelSetupCommand,
  buildAigwSetupCommand,
  buildMaskedAigwOtelSetupCommand,
  buildMaskedAigwSetupCommand,
  detectDefaultSetupOS,
  normalizeSetupSiteRoot,
  resolveSetupEndpoints,
} from '../agent-setup-registry'

describe('agent setup registry', () => {
  it('registers a single Codex entry and enables model selection for OpenCode', () => {
    expect(AGENT_SETUP_REGISTRY.map((agent) => agent.id)).toEqual([
      'codex',
      'claude',
      'opencode',
    ])
    expect(
      AGENT_SETUP_REGISTRY.find((agent) => agent.id === 'opencode')
    ).toMatchObject({
      supportsModelPicker: true,
    })
  })

  it.each([
    [' https://api.example.com///v1/// ', 'https://api.example.com'],
    [
      'https://api.example.com/gateway//v1beta/',
      'https://api.example.com/gateway',
    ],
    ['https://api.example.com/gateway///', 'https://api.example.com/gateway'],
    ['https://api.example.com/v1//v1beta/', 'https://api.example.com'],
    ['https://api.example.com/my-v1', 'https://api.example.com/my-v1'],
  ])('normalizes %s to %s', (input, expected) => {
    expect(normalizeSetupSiteRoot(input)).toBe(expected)
  })

  it('deduplicates normalized routes and keeps the first route metadata', () => {
    expect(
      resolveSetupEndpoints({
        api_info_enabled: true,
        server_address: 'https://unused.example.com',
        api_info: [
          {
            url: 'https://global.example.com/v1/',
            route: 'Global',
            description: 'Global route',
            color: 'blue',
          },
          { url: 'https://global.example.com///v1beta', route: 'Duplicate' },
          { url: 'https://regional.example.com/', label: 'Regional' },
          { url: ' ' },
        ],
      })
    ).toEqual([
      {
        url: 'https://global.example.com',
        route: 'Global',
        description: 'Global route',
        color: 'blue',
      },
      { url: 'https://regional.example.com', label: 'Regional' },
    ])
  })

  it('falls back to the configured server or the current origin', () => {
    expect(
      resolveSetupEndpoints({
        api_info_enabled: false,
        api_info: [{ url: 'https://hidden.example.com' }],
        server_address: ' https://server.example.com//v1beta/ ',
      })
    ).toEqual([{ url: 'https://server.example.com' }])
    expect(
      resolveSetupEndpoints({ api_info_enabled: true, api_info: [] })
    ).toEqual([{ url: window.location.origin }])
  })

  it.each([
    ['Mozilla/5.0 (Windows NT 10.0)', '', 'windows'],
    ['', 'Win32', 'windows'],
    ['', 'Darwin', 'unix'],
    ['Mozilla/5.0 (X11; Linux x86_64)', 'Linux x86_64', 'unix'],
  ])(
    'detects the terminal for UA %s and platform %s',
    (ua, platform, expected) => {
      vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(ua)
      vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform)
      expect(detectDefaultSetupOS()).toBe(expected)
    }
  )
})

describe('setup commands', () => {
  const options = {
    siteRoot: "https://api.example.com/team's/v1/",
    apiKey: "sk-key'fragment",
    agentId: 'opencode',
    models: ["-model'1", 'model-2'],
  }

  it.each(['https', 'HTTPS'])(
    'restricts curl to HTTPS and escapes POSIX arguments for %s',
    (scheme) => {
      const siteRoot = ` ${scheme}://api.example.com/team's/v1/ `
      expect(buildAigwSetupCommand({ ...options, siteRoot, os: 'unix' })).toBe(
        String.raw`curl -fsSL --proto '=https' --tlsv1.2 --connect-timeout 10 --max-time 60 '${scheme}://api.example.com/team'\''s/scripts/aigw-setup.sh' | sh -s -- '${scheme}://api.example.com/team'\''s' 'sk-key'\''fragment' 'opencode' --models='-model'\''1,model-2' --yes`
      )
    }
  )

  it.each(['http://localhost', 'http://127.0.0.1'])(
    'keeps the HTTP curl flags for %s',
    (siteRoot) => {
      expect(
        buildAigwSetupCommand({
          siteRoot: `${siteRoot}/v1/`,
          apiKey: 'sk-fixture',
          agentId: 'codex',
          os: 'unix',
        })
      ).toBe(
        `curl -fsSL --connect-timeout 10 --max-time 60 '${siteRoot}/scripts/aigw-setup.sh' | sh -s -- '${siteRoot}' 'sk-fixture' 'codex' --yes`
      )
    }
  )

  it('escapes every quoted argument for PowerShell', () => {
    expect(buildAigwSetupCommand({ ...options, os: 'windows' })).toBe(
      "& ([scriptblock]::Create((irm -UseBasicParsing -TimeoutSec 30 'https://api.example.com/team''s/scripts/aigw-setup.ps1'))) 'https://api.example.com/team''s' 'sk-key''fragment' 'opencode' --models='-model''1,model-2' --yes"
    )
  })

  it.each(["'", '\u2018', '\u2019', '\u201A', '\u201B'])(
    'doubles the PowerShell single-quote delimiter %s',
    (delimiter) => {
      expect(
        buildAigwSetupCommand({
          ...options,
          os: 'windows',
          models: [`model${delimiter}1`],
        })
      ).toContain(`--models='model${delimiter}${delimiter}1' --yes`)
    }
  )

  it('omits the models flag for an empty or omitted list and replaces the whole secret', () => {
    const input = { ...options, os: 'unix' as const }
    expect(buildAigwSetupCommand({ ...input, models: [] })).toMatch(
      /'opencode' --yes$/
    )
    const masked = buildMaskedAigwSetupCommand({ ...input, models: undefined })
    expect(masked).toMatch(/'sk-••••••••' 'opencode' --yes$/)
    expect(masked).not.toMatch(/fragment|sk-key/)
  })

  it('builds OTel telemetry setup and disable commands without altering AGENT_SETUP_REGISTRY', () => {
    expect(
      buildAigwOtelSetupCommand({
        siteRoot: 'https://ai.2ray.wang/v1/',
        apiKey: 'sk-otel-123',
        agentId: 'antigravity-otel',
        os: 'unix',
      })
    ).toBe(
      "curl -fsSL --proto '=https' --tlsv1.2 --connect-timeout 10 --max-time 60 'https://ai.2ray.wang/scripts/aigw-setup.sh' | sh -s -- 'https://ai.2ray.wang' 'sk-otel-123' 'antigravity-otel' --yes"
    )
    expect(
      buildMaskedAigwOtelSetupCommand({
        siteRoot: 'https://ai.2ray.wang',
        apiKey: 'sk-otel-123',
        agentId: 'codex-otel',
        os: 'windows',
      })
    ).toBe(
      "& ([scriptblock]::Create((irm -UseBasicParsing -TimeoutSec 30 'https://ai.2ray.wang/scripts/aigw-setup.ps1'))) 'https://ai.2ray.wang' 'sk-••••••••' 'codex-otel' --yes"
    )
    expect(
      buildAigwOtelDisableCommand({
        siteRoot: 'https://ai.2ray.wang/v1/',
        agentId: 'antigravity-otel',
        os: 'unix',
      })
    ).toBe(
      "curl -fsSL --proto '=https' --tlsv1.2 --connect-timeout 10 --max-time 60 'https://ai.2ray.wang/scripts/aigw-setup.sh' | sh -s -- 'https://ai.2ray.wang' --agent 'antigravity-otel' --disable --yes"
    )
    expect(
      buildAigwOtelDisableCommand({
        siteRoot: 'https://ai.2ray.wang',
        agentId: 'codex-otel',
        os: 'windows',
      })
    ).toBe(
      "& ([scriptblock]::Create((irm -UseBasicParsing -TimeoutSec 30 'https://ai.2ray.wang/scripts/aigw-setup.ps1'))) 'https://ai.2ray.wang' --agent 'codex-otel' --disable --yes"
    )
    expect(
      buildAigwOtelBackfillCommand({
        siteRoot: 'https://ai.2ray.wang/v1/',
        agentId: 'antigravity-otel',
        os: 'unix',
      })
    ).toBe(
      "curl -fsSL --proto '=https' --tlsv1.2 --connect-timeout 10 --max-time 60 'https://ai.2ray.wang/scripts/aigw-setup.sh' | sh -s -- 'https://ai.2ray.wang' --agent 'antigravity-otel' --backfill --yes"
    )
    expect(
      buildAigwOtelBackfillCommand({
        siteRoot: 'https://ai.2ray.wang',
        agentId: 'codex-otel',
        os: 'windows',
      })
    ).toBe(
      "& ([scriptblock]::Create((irm -UseBasicParsing -TimeoutSec 30 'https://ai.2ray.wang/scripts/aigw-setup.ps1'))) 'https://ai.2ray.wang' --agent 'codex-otel' --backfill --yes"
    )
  })
})
