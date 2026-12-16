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
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { TelemetryOnlySection } from '../components/telemetry-only-section'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string) => key,
  }),
}))

describe('TelemetryOnlySection', () => {
  const baseProps = {
    siteRoot: 'https://ai.2ray.wang',
    tokens: [],
    tokensLoading: false,
    selectedToken: null,
    resolvedApiKey: 'sk-secret-key-9999',
    keyLoading: false,
    keyLoadFailed: false,
    showKey: false,
    creatingToken: false,
    shellOS: 'unix' as const,
    onSelectToken: vi.fn(),
    onCreateToken: vi.fn(),
    onToggleShowKey: vi.fn(),
    onRetryKey: vi.fn(),
    onChangeShellOS: vi.fn(),
  }

  it('places Antigravity first and selects it by default, then switches to Codex (Personal Account)', () => {
    render(<TelemetryOnlySection {...baseProps} />)

    const agyButton = screen.getByRole('button', {
      name: /Antigravity \(App \/ CLI \/ IDE \/ ACP\)/i,
    })
    const codexButton = screen.getByRole('button', {
      name: /Codex \(Personal Account\)/i,
    })

    // Antigravity appears before Codex in DOM order.
    expect(
      agyButton.compareDocumentPosition(codexButton) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()

    // Default command targets antigravity-otel with masked key.
    expect(screen.getByText(/'antigravity-otel' --yes/)).toBeInTheDocument()
    expect(screen.queryByText(/sk-secret-key-9999/)).not.toBeInTheDocument()

    // Expanding backfill shows the keyless Antigravity backfill command.
    fireEvent.click(
      screen.getByRole('button', {
        name: /Manual backfill \/ preview local historical usage \(optional\)/i,
      })
    )
    expect(
      screen.getByText(/--agent 'antigravity-otel' --backfill --yes/)
    ).toBeInTheDocument()

    // Switching to Codex updates both enable and backfill commands to codex-otel.
    fireEvent.click(codexButton)
    expect(screen.getByText(/'codex-otel' --yes/)).toBeInTheDocument()
    expect(
      screen.getByText(/--agent 'codex-otel' --backfill --yes/)
    ).toBeInTheDocument()

    // Expanding --disable shows the keyless disable command.
    fireEvent.click(
      screen.getByRole('button', {
        name: /Disable \/ uninstall usage telemetry/i,
      })
    )
    expect(
      screen.getByText(/--agent 'codex-otel' --disable --yes/)
    ).toBeInTheDocument()
  })

  it('shows the one-click create button only when the user has no enabled tokens', () => {
    const onCreateToken = vi.fn()
    const { rerender } = render(
      <TelemetryOnlySection {...baseProps} onCreateToken={onCreateToken} />
    )

    const createButton = screen.getByRole('button', {
      name: /Create Personal API Key/i,
    })
    fireEvent.click(createButton)
    expect(onCreateToken).toHaveBeenCalledTimes(1)

    const existingToken = {
      id: 42,
      key: 'sk-abcd1234',
      status: 1,
      name: 'existing-key',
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

    rerender(
      <TelemetryOnlySection
        {...baseProps}
        tokens={[existingToken]}
        selectedToken={existingToken}
        onCreateToken={onCreateToken}
      />
    )

    expect(
      screen.queryByRole('button', { name: /Create Personal API Key/i })
    ).not.toBeInTheDocument()
    expect(screen.getByRole('combobox')).toBeInTheDocument()
  })
})
