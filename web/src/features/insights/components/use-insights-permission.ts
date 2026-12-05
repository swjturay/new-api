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
import { useEffect, useEffectEvent, useState } from 'react'

import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { hasInsightsAccess, selectCanViewInsights } from '../access'
import {
  clearInsightsQueries,
  INSIGHTS_QUERY_KEY,
  INSIGHTS_REFRESH_MS,
  isAccessDenied,
} from '../api'

type PermissionState = 'checking' | 'verified' | 'hidden' | 'error'

export function useInsightsPermission(autoRefresh: boolean) {
  const client = useQueryClient()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  const [state, setState] = useState<PermissionState>('checking')
  const [attempt, setAttempt] = useState(0)

  const refreshAfterCheck = useEffectEvent((refresh: boolean) => {
    if (refresh && autoRefresh && document.visibilityState === 'visible') {
      void client.invalidateQueries({ queryKey: INSIGHTS_QUERY_KEY })
    }
  })

  useEffect(() => {
    let pending: AbortController | undefined

    async function check(refresh: boolean) {
      pending?.abort()
      const controller = new AbortController()
      pending = controller
      const { signal } = controller
      setState(document.visibilityState === 'visible' ? 'checking' : 'hidden')
      // Stop any in-flight refresh before resolving the current permission.
      void client.cancelQueries({ queryKey: INSIGHTS_QUERY_KEY })

      const currentSession = () => {
        const auth = useAuthStore.getState().auth
        return (
          !signal.aborted &&
          auth.user?.id === userId &&
          auth.session?.sid === sessionId &&
          selectCanViewInsights(useAuthStore.getState())
        )
      }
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
        refreshAfterCheck(refresh)
        setState(document.visibilityState === 'visible' ? 'verified' : 'hidden')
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

    function onVisibilityChange() {
      if (document.visibilityState === 'visible') {
        void check(true)
      } else {
        setState('hidden')
        void client.cancelQueries({ queryKey: INSIGHTS_QUERY_KEY })
      }
    }

    void check(false)
    const interval = window.setInterval(
      () => void check(true),
      INSIGHTS_REFRESH_MS
    )
    document.addEventListener('visibilitychange', onVisibilityChange)
    return () => {
      pending?.abort()
      window.clearInterval(interval)
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  }, [attempt, client, sessionId, userId])

  return { state, retry: () => setAttempt((value) => value + 1) }
}
