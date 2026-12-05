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
export type CostContributor = {
  id: number
  name: string
  department_id: string
  department: string
  status: number
  deleted?: boolean
}

export const COST_PAYMENT_METHODS = ['subscription', 'payg', 'other'] as const
export type CostPaymentMethod = (typeof COST_PAYMENT_METHODS)[number]

export type CostAccountItem = {
  account_key: string
  channel_id: number | null
  name: string
  platform: string
  auth_type: string
  status: string
  is_archived: boolean
  deleted_month: string
  registered: boolean
  inherited: boolean
  configuration_month?: string
  contributor?: CostContributor | null
  payment_method?: CostPaymentMethod | ''
  request_count: number
  tokens: number
  platform_cost: string
  actual_cost: string | null
  savings: string | null
  previous_actual_cost: string | null
  previous_actual_cost_month?: string
  notes: string
  updated_by?: CostContributor | null
  updated_at: number | null
  cpr_telemetry?: {
    status: string
    plan_type_display: string
    weekly_used_percent: number | null
    proxy_name: string
  } | null
}

type CostTotals = {
  platform_cost: string
  actual_cost: string
  savings: string
  completed_accounts: number
  total_accounts: number
}

type DepartmentUsage = {
  id: string
  name: string
  request_count: number
  tokens: number
  platform_cost: string
}

type ContributionCounts = {
  contributor_count: number
  account_count: number
}

type CostOption = { value: string; label: string }

export type CostDashboard = {
  month: string
  in_progress: boolean
  summary: CostTotals & ContributionCounts
  trend: (CostTotals & { month: string })[]
  contribution_departments: (DepartmentUsage &
    CostTotals &
    ContributionCounts)[]
  usage_departments: DepartmentUsage[]
  flows: {
    contribution_department_id: string
    contribution_department: string
    usage_department_id: string
    usage_department: string
    platform_cost: string
  }[]
  accounts: {
    items: CostAccountItem[]
    total: number
    page: number
    page_size: number
    pages: number
  }
  dimensions: {
    contributors: CostContributor[]
    departments: CostOption[]
    platforms: string[]
    statuses: string[]
    payment_methods: CostOption[]
  }
}

export type CostFilters = {
  month: string
  department: string
  platform: string
  q: string
  contributor: string
  payment_method: string
  status: string
  completeness: string
  registration: string
  page: number
  page_size: number
}

export type CostMonthRecord = {
  contributor_user_id: number
  payment_method: CostPaymentMethod
  actual_cost: string | null
  notes: string
}
