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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { SignOutDialog } from '@/components/sign-out-dialog'
import { logout } from '@/features/auth/api'
import { clearAuthenticatedClientState } from '@/lib/auth-session'

const navigateMock = vi.fn()

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigateMock,
}))

vi.mock('@/features/auth/api', () => ({
  logout: vi.fn(),
}))

vi.mock('@/lib/auth-session', () => ({
  clearAuthenticatedClientState: vi.fn(),
}))

vi.mock('@/components/confirm-dialog', () => ({
  ConfirmDialog: ({
    open,
    confirmText,
    handleConfirm,
  }: {
    open: boolean
    confirmText?: ReactNode
    handleConfirm: () => void
  }) =>
    open ? (
      <button type='button' onClick={handleConfirm}>
        {confirmText}
      </button>
    ) : null,
}))

describe('SignOutDialog', () => {
  const assignMock = vi.fn()
  const originalLocation = window.location

  beforeEach(() => {
    vi.clearAllMocks()
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: {
        ...originalLocation,
        assign: assignMock,
      },
    })
  })

  afterEach(() => {
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
  })

  function renderDialog() {
    const queryClient = new QueryClient()
    return render(
      <QueryClientProvider client={queryClient}>
        <SignOutDialog open onOpenChange={vi.fn()} />
      </QueryClientProvider>
    )
  }

  it('redirects to IdP logout URL when backend returns an https logout_redirect_url', async () => {
    const idpLogoutUrl =
      'https://uniportal.huawei.com/saaslogin1/oauth2/logout?clientId=SHHS-AI&redirect=https%3A%2F%2Fai.2ray.wang%2Fsign-in'
    vi.mocked(logout).mockResolvedValue({
      success: true,
      message: '',
      data: {
        revoked_sid: 'sid-1',
        cookie_cleared: true,
        logout_redirect_url: idpLogoutUrl,
      },
    })

    renderDialog()
    await userEvent.click(screen.getByRole('button', { name: 'Sign out' }))

    await waitFor(() => {
      expect(clearAuthenticatedClientState).toHaveBeenCalledTimes(1)
      expect(assignMock).toHaveBeenCalledWith(idpLogoutUrl)
    })
    expect(navigateMock).not.toHaveBeenCalled()
  })

  it('falls back to local /sign-in navigation when logout_redirect_url is absent or non-https', async () => {
    vi.mocked(logout).mockResolvedValue({
      success: true,
      message: '',
      data: {
        revoked_sid: 'sid-2',
        cookie_cleared: true,
        logout_redirect_url: 'javascript:alert(1)',
      },
    })

    renderDialog()
    await userEvent.click(screen.getByRole('button', { name: 'Sign out' }))

    await waitFor(() => {
      expect(clearAuthenticatedClientState).toHaveBeenCalledTimes(1)
      expect(navigateMock).toHaveBeenCalledWith({
        to: '/sign-in',
        replace: true,
      })
    })
    expect(assignMock).not.toHaveBeenCalled()
  })
})
