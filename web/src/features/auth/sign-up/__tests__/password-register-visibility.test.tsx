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
import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { SignIn } from '@/features/auth/sign-in'
import { SignUpForm } from '@/features/auth/sign-up/components/sign-up-form'
import type { SystemStatus } from '@/features/auth/types'

let mockStatus: SystemStatus | null = null

vi.mock('@/hooks/use-status', () => ({
  useStatus: () => ({ status: mockStatus }),
}))

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children, to }: { children: ReactNode; to: string }) => (
    <a href={to}>{children}</a>
  ),
  useSearch: () => ({ redirect: undefined }),
  useNavigate: () => vi.fn(),
}))

vi.mock('@/features/auth/auth-layout', () => ({
  AuthLayout: ({ children }: { children: ReactNode }) => <div>{children}</div>,
}))

vi.mock('@/features/auth/sign-in/components/user-auth-form', () => ({
  UserAuthForm: () => <div data-testid='user-auth-form' />,
}))

vi.mock('@/features/auth/components/terms-footer', () => ({
  TermsFooter: () => null,
}))

vi.mock('@/features/auth/hooks/use-auth-redirect', () => ({
  useAuthRedirect: () => ({
    redirectToLogin: vi.fn(),
    handleLoginResult: vi.fn(),
  }),
}))

vi.mock('@/features/auth/hooks/use-oauth-login', () => ({
  useOAuthLogin: () => ({
    isLoading: false,
    githubButtonText: '',
    githubButtonDisabled: false,
    handleGitHubLogin: vi.fn(),
    handleDiscordLogin: vi.fn(),
    handleOIDCLogin: vi.fn(),
    handleLinuxDOLogin: vi.fn(),
    handleTelegramLogin: vi.fn(),
    handleCustomOAuthLogin: vi.fn(),
  }),
}))

const uniportalProvider = {
  id: 1,
  name: '华为 UniPortal',
  slug: 'uniportal',
  icon: '',
  client_id: 'SHHS-AI',
  authorization_endpoint:
    'https://uniportal.huawei.com/saaslogin1/oauth2/v3/authorize',
  scopes: 'openid email',
}

describe('password registration visibility', () => {
  beforeEach(() => {
    mockStatus = null
  })

  it('hides Sign up link on SignIn when password registration is disabled', () => {
    mockStatus = {
      register_enabled: true,
      password_register_enabled: false,
      custom_oauth_providers: [uniportalProvider],
    }

    render(<SignIn />)
    expect(screen.queryByRole('link', { name: 'Sign up' })).toBeNull()
  })

  it('shows Sign up link on SignIn when both register and password register are enabled', () => {
    mockStatus = {
      register_enabled: true,
      password_register_enabled: true,
    }

    render(<SignIn />)
    expect(screen.getByRole('link', { name: 'Sign up' })).toBeTruthy()
  })

  it('hides email/password form on SignUpForm and keeps only OAuth providers without divider when password registration is disabled', () => {
    mockStatus = {
      register_enabled: true,
      password_register_enabled: false,
      email_verification: true,
      custom_oauth_providers: [uniportalProvider],
    }

    render(<SignUpForm />)

    expect(screen.queryByPlaceholderText('name@example.com')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Create account' })).toBeNull()
    expect(screen.queryByText('Or continue with')).toBeNull()
    expect(
      screen.getByRole('button', { name: /华为 UniPortal/ })
    ).toBeTruthy()
    expect(
      screen.getByText(
        'Password registration has been disabled by administrator, please use third-party account verification'
      )
    ).toBeTruthy()
  })

  it('hides both form and OAuth registration buttons when RegisterEnabled is false', () => {
    mockStatus = {
      register_enabled: false,
      password_register_enabled: false,
      custom_oauth_providers: [uniportalProvider],
    }

    render(<SignUpForm />)

    expect(screen.queryByRole('button', { name: 'Create account' })).toBeNull()
    expect(
      screen.queryByRole('button', { name: /华为 UniPortal/ })
    ).toBeNull()
    expect(
      screen.getByText('New user registration has been disabled by administrator')
    ).toBeTruthy()
  })
})
