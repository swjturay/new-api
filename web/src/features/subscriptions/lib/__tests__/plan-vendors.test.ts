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
import { expect, it } from 'vitest'

import type { SubscriptionPlan } from '../../types'
import {
  formValuesToPlanPayload,
  PLAN_FORM_DEFAULTS,
  planToFormValues,
} from '../plan-form'

it('preserves restricted vendor IDs and explicitly clears restrictions on save', () => {
  const plan: SubscriptionPlan = {
    ...PLAN_FORM_DEFAULTS,
    id: 1,
    currency: 'USD',
    vendor_ids: [2, 5],
  }
  const values = planToFormValues(plan)
  expect(formValuesToPlanPayload(values).plan.vendor_ids).toEqual([2, 5])
  expect(
    formValuesToPlanPayload({ ...values, vendor_ids: [] }).plan.vendor_ids
  ).toEqual([])
  expect(
    planToFormValues({ ...plan, vendor_ids: undefined }).vendor_ids
  ).toEqual([])
  expect(formValuesToPlanPayload(PLAN_FORM_DEFAULTS).plan.vendor_ids).toEqual(
    []
  )
})
