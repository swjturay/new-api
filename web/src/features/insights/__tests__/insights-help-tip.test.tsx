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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it } from 'vitest'

import { InsightsContext } from '../components/insights-context'
import { InsightsHelpTip } from '../components/insights-help-tip'
import type { InsightsBootstrap } from '../types'

const bootstrap: InsightsBootstrap = {
  timezone: 'UTC',
  generated_at: '2026-10-15T00:00:00Z',
  today: '2026-10-15',
  can_view_insights: true,
  is_admin: false,
  departments: [],
  models: [],
  coverage: {
    start_date: '2026-07-01',
    end_date: '2026-10-15',
    has_sub2api_archive: false,
  },
}

function HelpTipFixture(props: { enabled: boolean }) {
  return (
    <InsightsContext
      value={{ bootstrap, enabled: props.enabled, scope: 'test' }}
    >
      <InsightsHelpTip label='About cost'>
        Cost includes confirmed months.
      </InsightsHelpTip>
    </InsightsContext>
  )
}

afterEach(cleanup)

it.each(['click', 'tap', 'keyboard'])(
  'opens on %s and closes when permission is rechecked',
  async (interaction) => {
    const user = userEvent.setup()
    const { rerender } = render(<HelpTipFixture enabled />)
    const trigger = screen.getByRole('button', { name: 'About cost' })
    expect(trigger).toHaveAttribute('aria-expanded', 'false')

    switch (interaction) {
      case 'tap':
        await user.pointer({ keys: '[TouchA]', target: trigger })
        break
      case 'keyboard':
        await user.tab()
        expect(trigger).toHaveFocus()
        await user.keyboard('{Enter}')
        break
      default:
        await user.click(trigger)
    }

    expect(
      await screen.findByRole('dialog', { name: 'About cost' })
    ).toHaveTextContent('Cost includes confirmed months.')
    expect(trigger).toHaveAttribute('aria-expanded', 'true')

    rerender(<HelpTipFixture enabled={false} />)
    expect(
      screen.queryByText('Cost includes confirmed months.')
    ).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'About cost' })).toBeDisabled()

    rerender(<HelpTipFixture enabled />)
    expect(screen.getByRole('button', { name: 'About cost' })).toHaveAttribute(
      'aria-expanded',
      'false'
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  }
)
