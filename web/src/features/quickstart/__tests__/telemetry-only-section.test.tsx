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
        name: /Backfill local historical usage \(optional\)/i,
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
})
