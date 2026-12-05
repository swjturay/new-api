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
import dayjs from '@/lib/dayjs'
import { formatCompactNumber, formatNumber } from '@/lib/format'

import type { DepartmentDetails, DepartmentOverview } from '../types'

export const HISTORY_START = '2026-07-01'
export const MIN_DEPARTMENT_DATE = '2020-01-01'
const MAX_DEPARTMENT_DAYS = 1_100
export const ALL_MONTHS = 'all'
export const UNASSIGNED = '__unassigned__'

export function clampDepartmentStart(from: string, to: string): string {
  if (!from) return from
  const earliest = to
    ? dayjs(to)
        .subtract(MAX_DEPARTMENT_DAYS - 1, 'day')
        .format('YYYY-MM-DD')
    : MIN_DEPARTMENT_DATE
  const min = earliest > MIN_DEPARTMENT_DATE ? earliest : MIN_DEPARTMENT_DATE
  return from < min ? min : from
}

export function formatMetric(
  value: number | null | undefined,
  locale: string | undefined,
  options: { denominator?: number; percent?: boolean; precise?: boolean } = {}
): string {
  if (value == null || !Number.isFinite(value) || options.denominator === 0) {
    return '—'
  }
  if (options.percent || options.precise) {
    return new Intl.NumberFormat(locale, {
      style: options.percent ? 'percent' : 'decimal',
      maximumSignificantDigits: options.precise ? 21 : undefined,
      maximumFractionDigits: 2,
    }).format(value)
  }
  return Math.abs(value) >= 1000
    ? formatCompactNumber(value, locale)
    : formatNumber(value, locale)
}

export function monthKey(bucket: string): string {
  return bucket.slice(0, 7)
}

export function monthlyActualCosts(
  series: DepartmentDetails['monthly_actual_cost']
): { points: { bucket: string; value: number }[]; total: number } {
  const points: { bucket: string; value: number }[] = []
  let total = 0
  for (const entry of series) {
    if (entry.actual_cost === null) continue
    points.push({ bucket: monthKey(entry.month), value: entry.actual_cost })
    total += entry.actual_cost
  }
  points.sort((a, b) => a.bucket.localeCompare(b.bucket))
  return { points, total }
}

export function groupDepartments(
  distribution: DepartmentOverview['member_distribution'],
  other: string
) {
  const ranked = distribution
    .filter(({ count }) => count > 0)
    .sort((a, b) => b.count - a.count)
  const top = ranked
    .slice(0, 7)
    .map(({ id, name, count }) => ({ id, name, value: count }))
  const remainder = ranked.slice(7).reduce((sum, row) => sum + row.count, 0)
  if (remainder > 0) {
    top.push({ id: 'insights:other', name: other, value: remainder })
  }
  return top
}

type HeavyUser = {
  id: number
  name: string
  department: string
  tokens: number
}

export function heavyUsersForMonth(
  details: Pick<DepartmentDetails, 'member_pareto' | 'monthly_members'>,
  month: string
): HeavyUser[] {
  if (month === ALL_MONTHS) {
    return [...details.member_pareto]
      .sort((a, b) => b.tokens - a.tokens)
      .slice(0, 10)
  }

  const totals = new Map<number, HeavyUser>()
  for (const point of details.monthly_members) {
    if (monthKey(point.bucket) !== month) continue
    for (const user of point.members) {
      const existing = totals.get(user.id)
      totals.set(user.id, {
        id: user.id,
        name: user.name,
        department: user.department,
        tokens: (existing?.tokens ?? 0) + user.total_tokens,
      })
    }
  }
  return [...totals.values()].sort((a, b) => b.tokens - a.tokens).slice(0, 10)
}

const modelFamilies = [
  ['OpenAI', /(?:gpt|codex|(?:^|[\s:/_-])o[134](?:[\s:/_-]|$))/i, ['openai']],
  ['Anthropic', /claude/i, ['anthropic']],
  ['DeepSeek', /deepseek/i, ['deepseek']],
  ['ZhipuGLM', /glm/i, ['zai', 'z-ai', 'zhipu', 'glm']],
  ['Gemini', /gemini/i, ['gemini', 'google', 'antigravity']],
  ['xAI', /grok/i, ['xai', 'grok']],
  ['Qwen', /qwen/i, ['qwen', 'alibaba', 'dashscope']],
] as const

type Model = DepartmentDetails['model_series'][number]['models'][number]

export function modelFamily(model: Model): string {
  const id = model.model_id.split(':').at(-1)
  const identity = `${id} ${model.name}`
  const byName = modelFamilies.find(([, pattern]) => pattern.test(identity))
  if (byName) return byName[0]
  const platform = (
    model.platform || model.model_id.split(':')[0]
  ).toLowerCase()
  return (
    modelFamilies.find(([, , platforms]) =>
      platforms.some((name) => name === platform)
    )?.[0] ?? 'Other'
  )
}

export function modelFamilyTotals(
  series: DepartmentDetails['model_series'],
  byMonth: boolean
) {
  const totals = new Map<string, Map<string, number>>()
  for (const point of series) {
    const month = byMonth ? monthKey(point.bucket) : ALL_MONTHS
    const families = totals.get(month) ?? new Map<string, number>()
    for (const model of point.models) {
      const family = modelFamily(model)
      families.set(family, (families.get(family) ?? 0) + model.total_tokens)
    }
    totals.set(month, families)
  }
  return [...totals]
    .sort(([a], [b]) => a.localeCompare(b))
    .flatMap(([bucket, families]) =>
      [...families]
        .filter(([, value]) => value > 0)
        .sort(([, a], [, b]) => b - a)
        .map(([name, value]) => ({ bucket, name, value }))
    )
}
