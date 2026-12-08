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
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { hasInsightsAccess, selectCanViewInsights } from '../access'
import { clearInsightsQueries, isAccessDenied } from '../api'

type PermissionState = 'checking' | 'verified' | 'error'

export function useInsightsPermission() {
  const client = useQueryClient()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const [state, setState] = useState<PermissionState>('checking')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller

    const currentSession = () => {
      const auth = useAuthStore.getState().auth
      return (
        !signal.aborted &&
        auth.user?.id === userId &&
        auth.session?.sid === sessionId &&
        selectCanViewInsights(useAuthStore.getState())
      )
    }

    async function check() {
      setState('checking')
      try {
        const response = await api.get<{
          success: boolean
          message: string
          data: AuthUser
        }>('/api/user/self', {
          signal,
          disableDuplicate: true,
          skipErrorHandler: true,
        })
        if (!currentSession()) return
        const self = requireServerSuccess(response.data).data
        const auth = useAuthStore.getState().auth
        if (
          !auth.user ||
          !self ||
          self.id !== userId ||
          !Number.isFinite(self.role) ||
          (self.status !== undefined && !Number.isFinite(self.status)) ||
          (self.insights_access !== undefined &&
            typeof self.insights_access !== 'boolean')
        ) {
          setState('error')
          return
        }
        const updated = {
          ...auth.user,
          role: self.role,
          status: self.status,
          insights_access: Boolean(self.insights_access),
        }
        auth.setUser(updated)
        if (!hasInsightsAccess(updated)) {
          auth.denyInsights()
          clearInsightsQueries(client)
          return
        }
        setState('verified')
      } catch (error) {
        if (!currentSession()) return
        if (isAccessDenied(error)) {
          useAuthStore.getState().auth.denyInsights()
          clearInsightsQueries(client)
          return
        }
        setState('error')
      }
    }

    void check()
    return () => {
      controller.abort()
    }
  }, [attempt, client, sessionId, userId])

  return { state, retry: () => setAttempt((value) => value + 1) }
}
