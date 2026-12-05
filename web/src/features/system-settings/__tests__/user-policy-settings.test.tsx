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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SettingsPageProvider } from '../components/settings-page-context'
import { SystemBehaviorSection } from '../general/system-behavior-section'
import { RateLimitSection } from '../request-limits/rate-limit-section'

function renderSection(section: ReactNode) {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: true } })
  const actionsContainer = document.createElement('div')
  document.body.appendChild(actionsContainer)
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SettingsPageProvider actionsContainer={actionsContainer}>
        {section}
      </SettingsPageProvider>
    </QueryClientProvider>
  )
  return put
}

afterEach(() => {
  cleanup()
  document.body.replaceChildren()
  vi.restoreAllMocks()
})

it('saves only the department dictionary as a JSON string array', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({ data: { success: true, data: [] } })
  const put = renderSection(
    <SystemBehaviorSection
      defaultValues={{
        DefaultRegisterSubscriptionPlanIDs: [],
        DepartmentOptions: ['Sales'],
        DefaultCollapseSidebar: false,
        DemoSiteEnabled: false,
        SelfUseModeEnabled: false,
      }}
    />
  )
  await userEvent.type(
    screen.getByRole('textbox', { name: 'Department options' }),
    '{End}{Enter} Research {Enter}Sales'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'DepartmentOptions',
      value: '["Sales","Research"]',
    })
  )
  expect(put).toHaveBeenCalledTimes(1)
})

it('rejects a negative global concurrency limit and saves zero as unlimited', async () => {
  const put = renderSection(
    <RateLimitSection
      defaultValues={{
        DefaultUserMaxConcurrency: 8,
        ModelRequestRateLimitEnabled: false,
        ModelRequestRateLimitCount: 20,
        ModelRequestRateLimitDurationMinutes: 1,
        ModelRequestRateLimitSuccessCount: 10,
        ModelRequestRateLimitGroup: '{}',
      }}
    />
  )
  const input = screen.getByLabelText('Default maximum concurrency per user')
  await userEvent.clear(input)
  await userEvent.type(input, '-1')
  await userEvent.click(
    screen.getByRole('button', { name: 'Save rate limits' })
  )
  expect(
    await screen.findByText('Value must be at least 0')
  ).toBeInTheDocument()
  expect(put).not.toHaveBeenCalled()
  await userEvent.clear(input)
  await userEvent.type(input, '0')
  await userEvent.click(
    screen.getByRole('button', { name: 'Save rate limits' })
  )
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'DefaultUserMaxConcurrency',
      value: '0',
    })
  )
})

it('selects enabled registration plans and saves their numeric IDs', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValue({
      data: {
        success: true,
        data: [
          {
            plan: {
              id: 1,
              title: 'General',
              enabled: true,
              quota_reset_period: 'daily',
            },
          },
          {
            plan: {
              id: 2,
              title: 'Vendor',
              enabled: true,
              quota_reset_period: 'daily',
            },
          },
          { plan: { id: 3, title: 'Retired', enabled: false } },
        ],
      },
    })
  const put = renderSection(
    <SystemBehaviorSection
      defaultValues={{
        DepartmentOptions: [],
        DefaultRegisterSubscriptionPlanIDs: [1],
        DefaultCollapseSidebar: false,
        DemoSiteEnabled: false,
        SelfUseModeEnabled: false,
      }}
    />
  )
  const selector = screen.getByRole('combobox', {
    name: 'Default plans for self-registration',
  })
  await waitFor(() => expect(selector).toBeEnabled())
  await userEvent.click(selector)
  expect(get).toHaveBeenCalledWith('/api/subscription/admin/plans')
  expect(screen.queryByRole('option', { name: /Retired/ })).toBeNull()
  await userEvent.click(screen.getByRole('option', { name: /General/ }))
  await userEvent.click(screen.getByRole('option', { name: /Vendor/ }))
  await userEvent.keyboard('{Escape}')
  await userEvent.click(screen.getByRole('button', { name: 'Save Changes' }))
  await waitFor(() =>
    expect(put).toHaveBeenCalledWith('/api/option/', {
      key: 'DefaultRegisterSubscriptionPlanIDs',
      value: '[2]',
    })
  )
})
