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
import { useId } from 'react'

import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

export function InsightsSelect(props: {
  label: string
  value: string
  items: { value: string; label: string }[]
  onChange: (value: string) => void
  hideLabel?: boolean
  className?: string
}) {
  const id = useId()
  return (
    <div className='flex min-w-0 items-center gap-2'>
      {!props.hideLabel && (
        <Label
          htmlFor={id}
          className='text-muted-foreground shrink-0 text-xs font-semibold'
        >
          {props.label}
        </Label>
      )}
      <Select
        items={props.items}
        value={props.value}
        onValueChange={(next) => next !== null && props.onChange(next)}
      >
        <SelectTrigger
          id={id}
          aria-label={props.hideLabel ? props.label : undefined}
          className={cn(
            'h-[34px] max-w-52 min-w-[136px] shrink rounded-lg border-[var(--ins-border)] bg-[var(--ins-surface)] text-sm font-medium shadow-[var(--ins-shadow-sm)] hover:border-[var(--ins-border-strong)]',
            props.className
          )}
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent className='min-w-[var(--anchor-width)] rounded-lg border-[var(--ins-border)] bg-[var(--ins-surface)]'>
          <SelectGroup>
            {props.items.map((item) => (
              <SelectItem
                key={item.value}
                value={item.value}
                className='rounded-md text-sm'
              >
                {item.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </div>
  )
}
