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
import type { QuickstartOS } from './types'

export function detectQuickstartOS(): QuickstartOS {
  if (typeof navigator === 'undefined') return 'macos'
  const ua = navigator.userAgent || ''
  const platform = navigator.platform || ''
  if (/\bWindows\b/i.test(ua) || /^Win/i.test(platform)) return 'windows'
  if (/\bLinux\b/i.test(ua) && !/\bAndroid\b/i.test(ua)) return 'linux'
  return 'macos'
}

export function getOSDisplayLabel(os: QuickstartOS): string {
  if (os === 'windows') return 'Windows'
  if (os === 'linux') return 'Linux'
  return 'macOS'
}

export function formatMaskedSecret(rawKey: string, reveal: boolean): string {
  if (!rawKey) return 'sk-••••••••'
  const full = rawKey.startsWith('sk-') ? rawKey : `sk-${rawKey}`
  if (reveal) return full
  if (full.length <= 12) return 'sk-••••••••'
  return `${full.slice(0, 6)}••••••••${full.slice(-4)}`
}

export interface CategorizedModels {
  coding: string[]
  reasoning: string[]
  fast: string[]
  other: string[]
}

const FAST_RE = /(flash|mini|nano|haiku|lite|luna|air|fast|turbo)/i
const REASONING_RE = /(opus|astra|reasoner|o1|o3|o4|pro|thinking|r1)/i
const CODING_RE = /(codex|sonnet|gpt-|claude|glm|deepseek|qwen|kimi|sol)/i

export function categorizeModels(models: readonly string[]): CategorizedModels {
  const unique = [...new Set(models.filter(Boolean))]
  const result: CategorizedModels = {
    coding: [],
    reasoning: [],
    fast: [],
    other: [],
  }

  for (const model of unique) {
    if (FAST_RE.test(model)) {
      result.fast.push(model)
    } else if (REASONING_RE.test(model)) {
      result.reasoning.push(model)
    } else if (CODING_RE.test(model)) {
      result.coding.push(model)
    } else {
      result.other.push(model)
    }
  }

  return result
}
