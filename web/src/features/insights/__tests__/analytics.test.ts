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
import { describe, expect, it } from 'vitest'

import { toIntlLocale } from '@/i18n/languages'

import {
  ALL_MONTHS,
  formatCnyCostAxis,
  formatCostAmount,
  formatMetric,
  formatMonthLabel,
  groupDepartments,
  heavyUsersForMonth,
  modelFamily,
  modelFamilyTotals,
  monthlyActualCosts,
} from '../departments/analytics'
import { pieSpec } from '../departments/chart-specs'
import type { DepartmentDetails } from '../types'

describe('department metrics', () => {
  it('distinguishes missing ratios from measured zero values', () => {
    expect(formatMetric(null, 'en')).toBe('—')
    expect(formatMetric(0, 'en', { denominator: 0 })).toBe('—')
    expect(formatMetric(0, 'en', { denominator: 5, percent: true })).toBe('0%')
    expect(formatMetric(0, 'en')).toBe('0')
    expect(formatMetric(0.142857, 'en', { percent: true })).toBe('14.29%')
    expect(formatMetric(0.142857, 'en', { percent: true, precise: true })).toBe(
      '14.2857%'
    )
    expect(formatMetric(1234567, 'en')).toBe('1.2M')
    expect(formatMetric(1234567, 'en', { precise: true })).toBe('1,234,567')
  })

  it.each(['en', 'zhCN', 'zhTW', 'fr', 'ja', 'ru', 'vi', 'invalid_locale'])(
    'formats using the normalized %s locale',
    (language) => {
      expect(
        formatMetric(123456, toIntlLocale(language), { precise: true })
      ).toBe(new Intl.NumberFormat(toIntlLocale(language)).format(123456))
    }
  )
})

describe('department distribution', () => {
  it('ranks positive counts, keeps seven departments and combines the remaining counts', () => {
    const grouped = groupDepartments(
      [
        { id: 'zero', name: 'Zero', count: 0 },
        { id: 'ops', name: 'Operations', count: 6 },
        { id: 'design', name: 'Design', count: 15 },
        { id: 'test', name: 'Testing', count: 8 },
        { id: 'eng', name: 'Engineering', count: 40 },
        { id: 'finance', name: 'Finance', count: 5 },
        { id: 'infra', name: 'Infrastructure', count: 20 },
        { id: 'sales', name: 'Sales', count: 13 },
        { id: 'support', name: 'Support', count: 4 },
        { id: 'product', name: 'Product', count: 10 },
        { id: '__unassigned__', name: 'Unassigned', count: 12 },
      ],
      (count) => `Other ${count} departments`
    )
    expect(grouped.map(({ id }) => id)).toEqual([
      'eng',
      'infra',
      'design',
      'sales',
      'product',
      'test',
      'ops',
      'insights:other',
    ])
    expect(grouped.at(-1)).toMatchObject({
      name: 'Other 3 departments',
      value: 21,
    })
    expect(groupDepartments([], () => 'Other')).toEqual([])
  })
})

const model = (id: string, platform: string, tokens = 0) => ({
  model_id: id,
  name: id,
  platform,
  total_tokens: tokens,
  usage_count: 0,
})

describe('model family charts', () => {
  it.each([
    ['gateway:o4-mini', 'gateway', 'OpenAI'],
    ['gateway:claude-sonnet', 'gateway', 'Anthropic'],
    ['gateway:deepseek-r1', 'openai', 'DeepSeek'],
    ['glm-5', 'gateway', 'ZhipuGLM'],
    ['flash', 'antigravity', 'Gemini'],
    ['grok-4', 'gateway', 'xAI'],
    ['qwen-plus', 'gateway', 'Qwen'],
    ['unknown-model', 'gateway', 'Other'],
  ])('classifies %s on %s as %s', (id, platform, family) => {
    expect(modelFamily(model(id, platform))).toBe(family)
  })

  it('sums tokens across providers and groups buckets by month on demand', () => {
    const series = [
      {
        bucket: '2026-07-01',
        models: [model('gpt-5', 'openai', 10), model('claude', 'anthropic', 8)],
      },
      { bucket: '2026-07-02', models: [model('alt:gpt-5', 'alt', 25)] },
      {
        bucket: '2026-08-01',
        models: [model('gpt-5', 'openai', 5), model('qwen', 'gateway')],
      },
    ]
    expect(modelFamilyTotals(series, false)).toEqual([
      { bucket: 'all', name: 'OpenAI', value: 40 },
      { bucket: 'all', name: 'Anthropic', value: 8 },
    ])
    expect(modelFamilyTotals(series, true)).toEqual([
      { bucket: '2026-07', name: 'OpenAI', value: 35 },
      { bucket: '2026-07', name: 'Anthropic', value: 8 },
      { bucket: '2026-08', name: 'OpenAI', value: 5 },
    ])
  })
})

describe('heavy users by month', () => {
  it('uses period rankings for all months and sums selected-month rows by member ID', () => {
    const details: Pick<
      DepartmentDetails,
      'member_pareto' | 'monthly_members'
    > = {
      member_pareto: [
        {
          id: 1,
          name: 'Alex',
          department: 'R&D',
          tokens: 31,
          ratio: 0.2,
          cumulative_ratio: 1,
        },
        {
          id: 2,
          name: 'Alex',
          department: 'Ops',
          tokens: 120,
          ratio: 0.8,
          cumulative_ratio: 0.8,
        },
      ],
      monthly_members: [
        {
          bucket: '2026-07-01T00:00:00+08:00',
          members: [
            { id: 1, name: 'Alex', department: 'R&D', total_tokens: 11 },
            { id: 2, name: 'Alex', department: 'Ops', total_tokens: 15 },
          ],
        },
        {
          bucket: '2026-07-15',
          members: [
            { id: 1, name: 'Alex', department: 'R&D', total_tokens: 20 },
          ],
        },
        {
          bucket: '2026-08',
          members: [
            { id: 2, name: 'Alex', department: 'Ops', total_tokens: 105 },
          ],
        },
      ],
    }
    expect(
      heavyUsersForMonth(details, ALL_MONTHS).map(({ id, tokens }) => [
        id,
        tokens,
      ])
    ).toEqual([
      [2, 120],
      [1, 31],
    ])
    expect(
      heavyUsersForMonth(details, '2026-07').map(({ id, tokens }) => [
        id,
        tokens,
      ])
    ).toEqual([
      [1, 31],
      [2, 15],
    ])
    expect(heavyUsersForMonth(details, '2026-09')).toEqual([])
  })

  it('caps the period list at ten members', () => {
    const member_pareto = Array.from({ length: 11 }, (_, index) => ({
      id: index,
      name: `Member ${index}`,
      department: 'Ops',
      tokens: index + 1,
      ratio: 0,
      cumulative_ratio: 0,
    }))
    expect(
      heavyUsersForMonth(
        { member_pareto, monthly_members: [] },
        ALL_MONTHS
      ).map(({ id }) => id)
    ).toEqual([10, 9, 8, 7, 6, 5, 4, 3, 2, 1])
  })
})

describe('department chart formatting', () => {
  it.each([
    ['zhCN', '2026年07月'],
    ['zhTW', '2026年07月'],
    ['en', 'Jul 2026'],
    ['fr', 'juil. 2026'],
    ['ja', '2026年7月'],
    ['ru', 'июль 2026 г.'],
    ['vi', 'thg 7 2026'],
  ])('formats an ISO month bucket in %s', (language, expected) => {
    expect(
      formatMonthLabel('2026-07-01T00:00:00+08:00', toIntlLocale(language))
    ).toBe(expected)
  })

  it('falls back to browser formatting for an invalid locale and preserves an invalid bucket', () => {
    const locale = toIntlLocale('invalid_locale')
    expect(formatMonthLabel('2026-07', locale)).toBe(
      formatMonthLabel('2026-07', undefined)
    )
    expect(formatMonthLabel('2026-13', 'en')).toBe('2026-13')
  })

  it('sorts closed confirmed costs and includes confirmed zero in the series', () => {
    const series = [
      { month: '2026-09', actual_cost: 0 },
      { month: '2026-10', actual_cost: 180 },
      { month: '2026-11', actual_cost: 220 },
      { month: '2026-08', actual_cost: null },
      { month: '2026-07', actual_cost: 6760 },
    ].map((point) => ({ ...point, platform_cost: 100, completeness: 1 }))
    expect(monthlyActualCosts(series, '2026-10')).toEqual({
      points: [
        { bucket: '2026-07', value: 6760 },
        { bucket: '2026-09', value: 0 },
      ],
      total: 6760,
    })
    expect(formatCostAmount(6760, 'CNY', 'zh-CN')).toBe('¥4.53万')
    expect(formatCostAmount(6760, 'USD', 'en')).toBe('$6,760.00')
    expect(formatCostAmount(6760, 'USD', 'en', true)).toBe('$6.76K')
    expect(formatCostAmount(0, 'CNY', 'zh-CN')).toBe('¥0.00万')
    expect(formatCostAmount(0, 'USD', 'en')).toBe('$0.00')
  })
})

describe('CNY cost axis', () => {
  it('uses yuan for zero and small ticks and ten-thousands for large ticks', () => {
    expect(
      [0, 0.0001, 0.1, 10, 10_000 / 6.7, 20_000 / 6.7].map((usd) =>
        formatCnyCostAxis(usd, 'zh-CN')
      )
    ).toEqual(['¥0', '¥0.00067', '¥0.67', '¥67', '¥1万', '¥2万'])
  })

  it.each([
    ['en', '¥1,234.5'],
    ['zhCN', '¥1,234.5'],
    ['zhTW', '¥1,234.5'],
    ['fr', '¥1 234,5'],
    ['ja', '¥1,234.5'],
    ['ru', '¥1 234,5'],
    ['vi', '¥1.234,5'],
  ])('localizes axis numbers for %s', (language, expected) => {
    expect(formatCnyCostAxis(1234.5 / 6.7, toIntlLocale(language))).toBe(
      expected
    )
  })

  it('uses runtime formatting when the interface locale is invalid', () => {
    expect(formatCnyCostAxis(100, toIntlLocale('invalid_locale'))).toBe(
      formatCnyCostAxis(100, undefined)
    )
  })
})

describe('pie legend labels', () => {
  const points = [
    { name: 'Primary', value: 824 },
    { name: 'Secondary', value: 170 },
    ...Array.from({ length: 6 }, (_, index) => ({
      name: `Small ${index + 1}`,
      value: 1,
    })),
  ]

  it.each([
    {
      kind: 'counts',
      locale: 'zh-CN',
      formatLabel: (value: number) => `${value}人`,
      expected: [
        'Primary · 824人',
        'Secondary · 170人',
        'Small 1 · 1人',
        'Small 2 · 1人',
        'Small 3 · 1人',
        'Small 4 · 1人',
        'Small 5 · 1人',
        'Small 6 · 1人',
      ],
    },
    {
      kind: 'localized percentages',
      locale: 'fr',
      formatLabel: (value: number, total: number) =>
        new Intl.NumberFormat('fr', {
          style: 'percent',
          maximumFractionDigits: 1,
        }).format(value / total),
      expected: [
        'Primary · 82,4 %',
        'Secondary · 17 %',
        'Small 1 · 0,1 %',
        'Small 2 · 0,1 %',
        'Small 3 · 0,1 %',
        'Small 4 · 0,1 %',
        'Small 5 · 0,1 %',
        'Small 6 · 0,1 %',
      ],
    },
  ])(
    'includes $kind for all eight slices in the legend',
    ({ locale, formatLabel, expected }) => {
      const legend = pieSpec(points, locale, formatLabel)?.legends
      const format =
        legend && !Array.isArray(legend) && 'item' in legend
          ? legend.item?.label?.formatMethod
          : undefined

      expect(
        points.map(({ name }, index) =>
          format?.(name, { label: name, shape: {} }, index)
        )
      ).toEqual(expected)
    }
  )
})
