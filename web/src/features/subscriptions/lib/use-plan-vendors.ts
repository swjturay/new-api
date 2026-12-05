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
import { useQuery } from '@tanstack/react-query'

import { getVendors } from '@/features/models/api'
import { vendorsQueryKeys } from '@/features/models/lib/query-keys'
import type { Vendor } from '@/features/models/types'
import { requireServerSuccess } from '@/lib/server-error-message'

export function usePlanVendors(enabled = true) {
  return useQuery({
    queryKey: vendorsQueryKeys.list({ allPages: true }),
    enabled,
    staleTime: 5 * 60 * 1000,
    queryFn: async () => {
      const vendors: Vendor[] = []
      for (let p = 1; ; p++) {
        const { data } = requireServerSuccess(
          await getVendors({ p, page_size: 100 })
        )
        if (!data?.items.length) break
        vendors.push(...data.items)
        if (vendors.length >= data.total) break
      }
      return vendors
    },
  })
}
