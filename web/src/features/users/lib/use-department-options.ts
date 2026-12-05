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
import {
  getOptionValue,
  useSystemOptions,
} from '@/features/system-settings/hooks/use-system-options'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

// The options endpoint is root-only. Other administrators can choose a built-in
// department or enter a custom name when the configured dictionary is unavailable.
const builtInDepartments = [
  '上海海思研发项目办公室',
  '智慧媒体开发部',
  '智慧家庭开发部',
  '短距穿戴开发部',
  '移动终端与MCU开发部',
  '芯片开发二部',
  '解决方案开发与验证部',
  '长距开发部',
  '信源技术开发部',
  '贝叶斯实验室',
  '架构设计与技术规划部',
  '鼎桥',
  '研发质量与运营部',
]

export function useDepartmentOptions() {
  const isRoot = useAuthStore((s) => s.auth.user?.role === ROLE.SUPER_ADMIN)
  const { data } = useSystemOptions(isRoot)
  if (!isRoot) return builtInDepartments
  return getOptionValue(Array.isArray(data?.data) ? data.data : undefined, {
    DepartmentOptions: [] as string[],
  }).DepartmentOptions
}
