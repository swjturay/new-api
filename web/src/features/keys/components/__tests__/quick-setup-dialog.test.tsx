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
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Toaster } from 'sonner'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { QuickSetupDialog } from '../dialogs/quick-setup-dialog'

const token = {
  id: 7,
  model_limits_enabled: true,
  model_limits: 'allowed-model, unavailable-model',
}
let client: QueryClient

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(STATUS_QUERY_KEY, {
    server_address: 'https://gateway.example.com/v1/',
    api_info_enabled: true,
    api_info: [],
  })
  client.setQueryDefaults(STATUS_QUERY_KEY, { staleTime: Infinity })
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('macOS')
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel')
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: true, data: { key: 'fixture-secret' } },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: ['allowed-model', 'disallowed-model'] },
  })
})

afterEach(() => {
  cleanup()
  client.clear()
})

function setup(open: boolean, selectedToken = token) {
  return (
    <QueryClientProvider client={client}>
      <QuickSetupDialog
        open={open}
        token={selectedToken}
        onOpenChange={() => {}}
      />
      <Toaster />
    </QueryClientProvider>
  )
}

it('fetches the key on open, allows a temporary reveal, and copies the real command while masked', async () => {
  const user = userEvent.setup()
  const writeText = vi.spyOn(navigator.clipboard, 'writeText')
  const persist = vi.spyOn(Storage.prototype, 'setItem')
  const initialUrl = window.location.href
  const view = render(setup(false))
  expect(api.post).not.toHaveBeenCalled()

  view.rerender(setup(true))
  const copy = await screen.findByRole('button', { name: 'Copy Command' })
  await waitFor(() => expect(copy).toBeEnabled())
  expect(api.post).toHaveBeenCalledWith('/api/token/7/key')
  const dialog = screen.getByRole('dialog', { name: 'One-Click Agent Setup' })
  expect(within(dialog).getByText('https://gateway.example.com')).toBeVisible()
  expect(dialog).toHaveTextContent("'sk-••••••••'")
  expect(dialog).not.toHaveTextContent('fixture-secret')

  await user.click(screen.getByRole('button', { name: 'Reveal API key' }))
  expect(dialog).toHaveTextContent("'sk-fixture-secret'")
  await user.click(screen.getByRole('button', { name: 'Hide API key' }))
  expect(dialog).not.toHaveTextContent('fixture-secret')
  await user.click(copy)
  expect(writeText).toHaveBeenCalledWith(
    "curl -fsSL --proto '=https' --tlsv1.2 --connect-timeout 10 --max-time 60 'https://gateway.example.com/scripts/aigw-setup.sh' | sh -s -- 'https://gateway.example.com' 'sk-fixture-secret' 'codex' --yes"
  )
  expect(await screen.findByText('Copied to clipboard')).toBeVisible()
  expect(persist.mock.calls.flat().join(' ')).not.toContain('fixture-secret')
  expect(window.location.href).toBe(initialUrl)
})

it('switches shell, agent, and route without displaying manual configuration', async () => {
  const user = userEvent.setup()
  client.setQueryData(STATUS_QUERY_KEY, {
    api_info_enabled: true,
    api_info: [
      { url: 'https://global.example.com/v1/', route: 'Global' },
      { url: 'https://regional.example.com/v1beta/', label: 'Regional' },
    ],
  })
  render(setup(true))
  const dialog = await screen.findByRole('dialog')
  expect(screen.getByRole('button', { name: /^Codex/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(screen.getByRole('button', { name: 'macOS / Linux' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  await user.click(screen.getByRole('button', { name: 'Windows PowerShell' }))
  await user.click(screen.getByRole('button', { name: /^Claude Code/ }))
  await user.click(screen.getByRole('combobox', { name: 'Route' }))
  await user.click(await screen.findByRole('option', { name: /Regional/ }))

  expect(
    screen.getByRole('button', { name: 'Windows PowerShell' })
  ).toHaveAttribute('aria-pressed', 'true')
  expect(screen.getByRole('button', { name: /^Claude Code/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(dialog).toHaveTextContent(
    "irm -UseBasicParsing -TimeoutSec 30 'https://regional.example.com/scripts/aigw-setup.ps1'"
  )
  expect(dialog).toHaveTextContent("'claude' --yes")
  expect(dialog).not.toHaveTextContent(
    /config\.toml|settings\.json|opencode\.json/
  )
  expect(within(dialog).queryByRole('tab')).not.toBeInTheDocument()
  expect(api.get).not.toHaveBeenCalled()
})

it('intersects the OpenCode picker with token limits and adds only selected models', async () => {
  const user = userEvent.setup()
  render(setup(true))
  const dialog = await screen.findByRole('dialog')
  expect(api.get).not.toHaveBeenCalled()

  await user.click(screen.getByRole('button', { name: /^OpenCode/ }))
  const picker = screen.getByRole('combobox', { name: 'Select models' })
  await waitFor(() => expect(picker).toBeEnabled())
  expect(api.get).toHaveBeenCalledWith('/api/user/models')
  expect(dialog).toHaveTextContent("'opencode' --yes")

  await user.click(picker)
  const allowedModel = await screen.findByRole('option', {
    name: 'allowed-model',
  })
  expect(
    screen.queryByRole('option', { name: 'disallowed-model' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('option', { name: 'unavailable-model' })
  ).not.toBeInTheDocument()
  await user.click(allowedModel)
  expect(dialog).toHaveTextContent("'opencode' --models='allowed-model' --yes")

  await user.keyboard('{Escape}')
  await user.click(screen.getByRole('button', { name: /^Codex/ }))
  expect(
    screen.queryByRole('combobox', { name: 'Select models' })
  ).not.toBeInTheDocument()
  expect(dialog).toHaveTextContent("'codex' --yes")
  expect(dialog).not.toHaveTextContent('--models')
})

it('keeps copy disabled after a failed key request and supports retry', async () => {
  const user = userEvent.setup()
  vi.mocked(api.post).mockResolvedValueOnce({ data: { success: false } })
  render(setup(true))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'Could not load the API key.'
  )
  const copy = screen.getByRole('button', { name: 'Copy Command' })
  expect(copy).toBeDisabled()
  await user.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(copy).toBeEnabled())
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

it('clears the revealed command when closed and displays the next key masked', async () => {
  const user = userEvent.setup()
  const view = render(setup(true))
  const reveal = await screen.findByRole('button', { name: 'Reveal API key' })
  await waitFor(() => expect(reveal).toBeEnabled())
  await user.click(reveal)
  expect(screen.getByRole('dialog')).toHaveTextContent('sk-fixture-secret')
  view.rerender(setup(false))
  await waitFor(() =>
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  )

  vi.mocked(api.post).mockResolvedValueOnce({
    data: { success: true, data: { key: 'sk-next-fixture' } },
  })
  view.rerender(setup(true, { ...token, id: 8 }))
  const dialog = await screen.findByRole('dialog')
  await waitFor(() => expect(dialog).toHaveTextContent('sk-••••••••'))
  expect(api.post).toHaveBeenLastCalledWith('/api/token/8/key')
  expect(dialog).not.toHaveTextContent(/fixture-secret|next-fixture/)
  await user.click(screen.getByRole('button', { name: 'Reveal API key' }))
  expect(dialog).toHaveTextContent("'sk-next-fixture'")
})
