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
import { describe, expect, test } from 'vitest'

import {
  createRegisterFormSchema,
  deriveUsernamePreviewFromEmail,
} from '@/features/auth/constants'

describe('sign-up email-derived username helpers', () => {
  test('derives lowercase preview from email prefix and truncates to 20 chars', () => {
    expect(deriveUsernamePreviewFromEmail('ZhangSan@hisilicon.com')).toBe(
      'zhangsan'
    )
    expect(deriveUsernamePreviewFromEmail('  user.name@huawei.com  ')).toBe(
      'user.name'
    )
    expect(
      deriveUsernamePreviewFromEmail('abcdefghijklmnopqrstuvwx@example.com')
    ).toBe('abcdefghijklmnopqrst')
    expect(deriveUsernamePreviewFromEmail('invalid-email')).toBe('')
    expect(deriveUsernamePreviewFromEmail('@huawei.com')).toBe('')
  })

  test('skips username validation when email verification is required', () => {
    const schema = createRegisterFormSchema(true)

    const valid = schema.safeParse({
      username: '',
      email: 'zhangsan@hisilicon.com',
      password: 'Password123',
      confirmPassword: 'Password123',
    })
    expect(valid.success).toBe(true)

    const missingEmail = schema.safeParse({
      username: '',
      email: '',
      password: 'Password123',
      confirmPassword: 'Password123',
    })
    expect(missingEmail.success).toBe(false)
  })

  test('requires manual username when email verification is disabled', () => {
    const schema = createRegisterFormSchema(false)

    const missingUsername = schema.safeParse({
      username: '',
      email: '',
      password: 'Password123',
      confirmPassword: 'Password123',
    })
    expect(missingUsername.success).toBe(false)

    const valid = schema.safeParse({
      username: 'zhangsan',
      email: '',
      password: 'Password123',
      confirmPassword: 'Password123',
    })
    expect(valid.success).toBe(true)
  })
})
