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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { ApiKey, ApiKeyFormData } from '@/features/keys/types'

import { StepConfigure } from '../components/step-configure'
import { Quickstart } from '../index'
import type { QuickstartAgent, QuickstartCatalog } from '../types'

const mockState = {
  status: {
    default_use_auto_group: true,
    server_address: 'https://ai.2ray.wang',
  } as Record<string, unknown>,
  tokens: [] as ApiKey[],
  userGroups: {
    auto: { desc: 'Auto', ratio: 'auto' },
    default: { desc: 'Default', ratio: 1 },
  } as Record<string, { desc: string; ratio: number | string }>,
  autoGroups: ['default'] as string[],
  createdPayloads: [] as ApiKeyFormData[],
  fetchedKeyIds: [] as number[],
}

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}))

vi.mock('sonner', () => ({
  toast: {
    success: vi.fn(),
    error: vi.fn(),
  },
}))

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useSearch: () => ({}),
}))

vi.mock('@/components/layout', () => ({
  PublicLayout: ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  ),
}))

vi.mock('@/components/page-transition', () => ({
  PageTransition: ({ children }: { children: ReactNode }) => (
    <div>{children}</div>
  ),
}))

vi.mock('@/hooks/use-status', () => ({
  useStatus: () => ({
    status: mockState.status,
  }),
}))

const sampleAgent: QuickstartAgent = {
  id: 'codex',
  name: 'Codex',
  subtitle: 'Coding agent',
  config_mode: 'one_click',
  setup_agent_id: 'codex',
  forms: [
    {
      id: 'cli',
      label: 'CLI',
      needs_os: true,
    },
  ],
}

const sampleCatalog: QuickstartCatalog = {
  agents: [sampleAgent],
  tips: [],
  faqs: [],
}

vi.mock('../api', () => ({
  getQuickstartConfig: vi.fn(async () => ({
    success: true,
    data: sampleCatalog,
  })),
}))

vi.mock('@/lib/api', () => ({
  getUserModels: vi.fn(async () => ({
    success: true,
    data: ['gpt-5.4'],
  })),
  getUserGroups: vi.fn(async () => ({
    success: true,
    data: mockState.userGroups,
  })),
}))

vi.mock('@/features/keys/api', () => ({
  getApiKeys: vi.fn(async () => ({
    success: true,
    data: { items: mockState.tokens },
  })),
  getTokenAutoGroups: vi.fn(async () => ({
    success: true,
    data: { groups: mockState.autoGroups, max_count: 5 },
  })),
  createApiKey: vi.fn(async (payload: ApiKeyFormData) => {
    mockState.createdPayloads.push(payload)
    const created: ApiKey = {
      id: 777,
      key: 'sk-created777',
      status: 1,
      name: payload.name,
      created_time: 1,
      accessed_time: 1,
      expired_time: payload.expired_time,
      remain_quota: payload.remain_quota,
      unlimited_quota: payload.unlimited_quota,
      model_limits_enabled: payload.model_limits_enabled,
      model_limits: payload.model_limits,
      allow_ips: payload.allow_ips,
      used_quota: 0,
      group: payload.group,
      auto_groups: null,
      cross_group_retry: payload.cross_group_retry,
      allow_user_quota_query: payload.allow_user_quota_query,
    }
    mockState.tokens = [created]
    return {
      success: true,
      message: '',
      data: { id: created.id },
    }
  }),
  fetchTokenKey: vi.fn(async (id: number) => {
    mockState.fetchedKeyIds.push(id)
    return {
      success: true,
      data: { key: `sk-real-key-${id}` },
    }
  }),
}))

function makeToken(id: number): ApiKey {
  return {
    id,
    key: `sk-masked-${id}`,
    status: 1,
    name: `token-${id}`,
    created_time: 1,
    accessed_time: 1,
    expired_time: -1,
    remain_quota: 0,
    unlimited_quota: true,
    model_limits_enabled: false,
    model_limits: '',
    allow_ips: '',
    used_quota: 0,
    group: 'auto',
    auto_groups: null,
    cross_group_retry: false,
    allow_user_quota_query: true,
  }
}

describe('StepConfigure token creation visibility', () => {
  const baseProps = {
    agent: sampleAgent,
    form: sampleAgent.forms[0],
    siteRoot: 'https://ai.2ray.wang',
    tokens: [] as ApiKey[],
    tokensLoading: false,
    selectedToken: null as ApiKey | null,
    resolvedApiKey: '',
    keyLoading: false,
    keyLoadFailed: false,
    showKey: false,
    creatingToken: false,
    effectiveShellOS: 'unix' as const,
    showInlineShellToggle: false,
    availableModels: ['gpt-5.4'],
    selectedModels: [] as string[],
    onSelectToken: vi.fn(),
    onCreateToken: vi.fn(),
    onToggleShowKey: vi.fn(),
    onRetryKey: vi.fn(),
    onChangeShellOS: vi.fn(),
    onChangeSelectedModels: vi.fn(),
  }

  it('hides the one-click create button when the user already has enabled tokens', () => {
    const { rerender } = render(<StepConfigure {...baseProps} />)
    expect(
      screen.getByRole('button', { name: /Create Personal API Key/i })
    ).toBeInTheDocument()

    const existing = makeToken(101)
    rerender(
      <StepConfigure
        {...baseProps}
        tokens={[existing]}
        selectedToken={existing}
      />
    )
    expect(
      screen.queryByRole('button', { name: /Create Personal API Key/i })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('combobox')).toBeInTheDocument()
  })
})

describe('Quickstart one-click token creation', () => {
  beforeEach(() => {
    mockState.status = {
      default_use_auto_group: true,
      server_address: 'https://ai.2ray.wang',
    }
    mockState.tokens = []
    mockState.userGroups = {
      auto: { desc: 'Auto', ratio: 'auto' },
      default: { desc: 'Default', ratio: 1 },
    }
    mockState.autoGroups = ['default']
    mockState.createdPayloads = []
    mockState.fetchedKeyIds = []
  })

  function renderQuickstart() {
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
      },
    })
    return render(
      <QueryClientProvider client={queryClient}>
        <Quickstart />
      </QueryClientProvider>
    )
  }

  it('creates token with auto group and allow_user_quota_query=true, then auto-selects it and hides the create button', async () => {
    renderQuickstart()

    const createButton = await screen.findByRole('button', {
      name: /Create Personal API Key/i,
    })
    fireEvent.click(createButton)

    await waitFor(() => {
      expect(mockState.createdPayloads).toHaveLength(1)
    })

    expect(mockState.createdPayloads[0]).toMatchObject({
      group: 'auto',
      auto_groups: [],
      allow_user_quota_query: true,
      unlimited_quota: true,
      cross_group_retry: false,
    })

    await waitFor(() => {
      expect(mockState.fetchedKeyIds).toContain(777)
      expect(
        screen.queryByRole('button', { name: /Create Personal API Key/i })
      ).not.toBeInTheDocument()
    })
  })

  it('falls back to empty group when default_use_auto_group is disabled', async () => {
    mockState.status = {
      default_use_auto_group: false,
      server_address: 'https://ai.2ray.wang',
    }

    renderQuickstart()

    const createButton = await screen.findByRole('button', {
      name: /Create Personal API Key/i,
    })
    fireEvent.click(createButton)

    await waitFor(() => {
      expect(mockState.createdPayloads).toHaveLength(1)
    })

    expect(mockState.createdPayloads[0]).toMatchObject({
      group: '',
      auto_groups: [],
      allow_user_quota_query: true,
    })
  })

  it('falls back to empty group when no global auto-groups are available to the user', async () => {
    mockState.autoGroups = ['vip-only']

    renderQuickstart()

    const createButton = await screen.findByRole('button', {
      name: /Create Personal API Key/i,
    })
    fireEvent.click(createButton)

    await waitFor(() => {
      expect(mockState.createdPayloads).toHaveLength(1)
    })

    expect(mockState.createdPayloads[0]).toMatchObject({
      group: '',
      auto_groups: [],
      allow_user_quota_query: true,
    })
  })
})
