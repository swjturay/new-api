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
import { describe, expect, test } from 'vitest'

import { parseHeaderNavModules } from '@/lib/nav-modules'

import { categorizeModels, formatMaskedSecret } from '../catalog-helpers'

describe('quickstart helpers', () => {
  test('categorizes models into coding, reasoning, fast, and other buckets', () => {
    const result = categorizeModels([
      'gpt-6.2-sol',
      'gpt-6.2-astra',
      'claude-sonnet-5',
      'claude-opus-5',
      'deepseek-flash',
      'gpt-6-luna',
      'custom-model-v1',
      'gpt-6.2-sol',
    ])

    expect(result.coding).toEqual(['gpt-6.2-sol', 'claude-sonnet-5'])
    expect(result.reasoning).toEqual(['gpt-6.2-astra', 'claude-opus-5'])
    expect(result.fast).toEqual(['deepseek-flash', 'gpt-6-luna'])
    expect(result.other).toEqual(['custom-model-v1'])
  })

  test('masks API keys by default and reveals when requested', () => {
    expect(formatMaskedSecret('abc123456789xyz', false)).toBe(
      'sk-abc••••••••9xyz'
    )
    expect(formatMaskedSecret('abc123456789xyz', true)).toBe(
      'sk-abc123456789xyz'
    )
    expect(formatMaskedSecret('sk-abc123456789xyz', true)).toBe(
      'sk-abc123456789xyz'
    )
  })

  test('defaults quickstart header nav module to enabled and requireAuth', () => {
    const modules = parseHeaderNavModules(undefined)
    expect(modules.quickstart).toEqual({ enabled: true, requireAuth: true })

    const parsed = parseHeaderNavModules(
      JSON.stringify({ pricing: { enabled: true, requireAuth: true } })
    )
    expect(parsed.quickstart).toEqual({ enabled: true, requireAuth: true })
  })
})
