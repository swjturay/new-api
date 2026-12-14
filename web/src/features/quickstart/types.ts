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
export type QuickstartOS = 'windows' | 'macos' | 'linux'

export type QuickstartConfigMode = 'one_click' | 'gui' | 'env'

export interface QuickstartPlatformInstall {
  unsupported?: boolean
  button_label?: string
  url?: string
  alt_button?: string
  alt_url?: string
  command_title?: string
  command?: string
  copy_command?: string
  note?: string
  fallback_agent?: string
}

export interface QuickstartAgentForm {
  id: string
  label: string
  needs_os: boolean
  source_tag?: string
  by_os?: Partial<Record<QuickstartOS, QuickstartPlatformInstall>>
  cross_platform?: QuickstartPlatformInstall
}

export interface QuickstartAgent {
  id: string
  name: string
  subtitle: string
  config_mode: QuickstartConfigMode
  setup_agent_id?: string
  supports_model_picker?: boolean
  launch_hint?: Record<string, string>
  launch_command_forms?: string[]
  prompts?: string[]
  forms: QuickstartAgentForm[]
}

export interface QuickstartTip {
  title: string
  description: string
}

export interface QuickstartFaq {
  question: string
  answer: string
}

export interface QuickstartCatalog {
  agents: QuickstartAgent[]
  tips: QuickstartTip[]
  faqs: QuickstartFaq[]
}

export interface QuickstartConfigResponse {
  success: boolean
  message?: string
  data?: QuickstartCatalog
}
