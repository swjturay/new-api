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
export type InsightsBootstrap = {
  timezone: string
  generated_at: string
  today: string
  can_view_insights: boolean
  is_admin: boolean
  departments: { value: string; label: string }[]
  models: { id: string; name: string; platform: string }[]
  coverage: {
    start_date: string
    end_date: string
    has_sub2api_archive: boolean
  }
}

export type Granularity = 'day' | 'week' | 'month'

export type DepartmentFilters = {
  from: string
  to: string
  granularity: Granularity
  departments: string[]
  models: string[]
}

export type DepartmentOverview = {
  summary: {
    total_members: number
    active_members: number
    request_count: number
    total_tokens: number
    daily_avg_tokens: number | null
    daily_per_capita_tokens: number | null
    output_tokens: number
    output_token_ratio: number | null
    cache_hit_rate: number | null
    natural_days: number
  }
  member_distribution: { id: string; name: string; count: number }[]
  user_growth: { bucket: string; users: number }[]
  series: {
    bucket: string
    total_tokens: number
    output_tokens: number
    cache_hit_rate: number | null
    departments: { id: string; name: string; total_tokens: number }[]
  }[]
  coverage: {
    status: string
    detail?: string
    start_date: string
    end_date: string
  }
}

type ParetoPoint = {
  name: string
  tokens: number
  ratio: number
  cumulative_ratio: number
}

export type DepartmentDetails = {
  department_pareto: (ParetoPoint & { id: string })[]
  member_pareto: (ParetoPoint & { id: number; department: string })[]
  monthly_members: {
    bucket: string
    members: {
      id: number
      name: string
      department: string
      total_tokens: number
    }[]
  }[]
  model_series: {
    bucket: string
    models: {
      model_id: string
      name: string
      platform: string
      total_tokens: number
      usage_count: number
    }[]
  }[]
  performance: {
    tpm: number | null
    rpm: number | null
    ttft_ms: number | null
    ttft_samples: number
    tpot_ms: number | null
    tpot_samples: number
    window_minutes: number
  }
  monthly_actual_cost: {
    month: string
    actual_cost: number | null
    platform_cost: number
    completeness: number
  }[]
}
