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
  CalendarDays,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
} from 'lucide-react'
import { useId, useState } from 'react'
import type { DateRange } from 'react-day-picker'
import { zhCN } from 'react-day-picker/locale'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Calendar } from '@/components/ui/calendar'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

const DAY_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/

function parseDay(value: string): Date | undefined {
  const match = DAY_PATTERN.exec(value)
  if (!match) return undefined
  const [, year, month, day] = match
  const parsed = new Date(Number(year), Number(month) - 1, Number(day), 12)
  if (
    parsed.getFullYear() !== Number(year) ||
    parsed.getMonth() !== Number(month) - 1 ||
    parsed.getDate() !== Number(day)
  ) {
    return undefined
  }
  return parsed
}

function formatDay(value: Date): string {
  const pad = (part: number) => String(part).padStart(2, '0')
  return `${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}`
}

export function InsightsDateRangePicker(props: {
  from: string
  to: string
  min: string
  max: string
  presets: { label: string; from: string; to: string }[]
  onChange: (from: string, to: string) => void
  className?: string
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const isZh = Boolean(locale?.startsWith('zh'))
  const id = useId()
  const [open, setOpen] = useState(false)
  const [draftFrom, setDraftFrom] = useState(props.from)
  const [draftTo, setDraftTo] = useState(props.to)

  const start = parseDay(draftFrom)
  const end = parseDay(draftTo)
  const minDate = parseDay(props.min)
  const maxDate = parseDay(props.max)
  const valid = Boolean(
    start &&
      end &&
      draftFrom <= draftTo &&
      draftFrom >= props.min &&
      draftTo <= props.max
  )
  const selected: DateRange | undefined = start
    ? { from: start, to: end }
    : undefined

  const handleOpenChange = (next: boolean) => {
    setOpen(next)
    if (next) {
      setDraftFrom(props.from)
      setDraftTo(props.to)
    }
  }

  const applyRange = (from: string, to: string) => {
    props.onChange(from, to)
    setOpen(false)
  }

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            className={cn(
              'h-[34px] min-w-[238px] justify-start gap-2 rounded-lg border-[var(--ins-border)] bg-[var(--ins-surface)] px-3 text-sm font-medium text-[var(--ins-ink)] shadow-[var(--ins-shadow-sm)] hover:border-[var(--ins-border-strong)] hover:bg-[var(--ins-surface-subtle)]',
              props.className
            )}
            aria-label={t('Date range')}
          />
        }
      >
        <CalendarDays
          aria-hidden='true'
          className='size-4 shrink-0 text-[var(--ins-muted)]'
        />
        <span className='tabular-nums'>
          {props.from} – {props.to}
        </span>
        <ChevronDown
          aria-hidden='true'
          className='ml-auto size-4 shrink-0 text-[var(--ins-muted)]'
        />
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className='w-[min(35rem,calc(100vw-32px))] gap-0 overflow-hidden rounded-xl border border-[var(--ins-border)] bg-[var(--ins-surface)] p-0 shadow-lg ring-0'
      >
        <div className='flex flex-wrap gap-1.5 border-b border-[var(--ins-border)] bg-[var(--ins-surface-subtle)]/60 px-3 py-2.5'>
          {props.presets.map((preset) => {
            const active =
              props.from === preset.from && props.to === preset.to
            return (
              <Button
                key={preset.label}
                type='button'
                size='sm'
                variant={active ? 'secondary' : 'ghost'}
                aria-pressed={active}
                className={cn(
                  'h-7 rounded-md px-2.5 text-xs font-medium',
                  active
                    ? 'bg-[var(--ins-primary-soft)] text-[var(--ins-primary)] hover:bg-[var(--ins-primary-soft)]'
                    : 'text-[var(--ins-muted)] hover:bg-[var(--ins-surface)] hover:text-[var(--ins-ink)]'
                )}
                onClick={() => applyRange(preset.from, preset.to)}
              >
                {preset.label}
              </Button>
            )
          })}
        </div>

        <div className='grid sm:grid-cols-[1fr_13.5rem]'>
          <div className='flex items-center justify-center p-2'>
            <Calendar
              mode='range'
              locale={isZh ? zhCN : undefined}
              selected={selected}
              defaultMonth={end || start || maxDate}
              disabled={[
                ...(minDate ? [{ before: minDate }] : []),
                ...(maxDate ? [{ after: maxDate }] : []),
              ]}
              onSelect={(range) => {
                setDraftFrom(range?.from ? formatDay(range.from) : '')
                setDraftTo(range?.to ? formatDay(range.to) : '')
              }}
            />
          </div>

          <div className='flex flex-col justify-between border-t border-[var(--ins-border)] p-4 sm:border-t-0 sm:border-l'>
            <div className='grid gap-3'>
              <div className='grid gap-1.5'>
                <Label
                  htmlFor={`${id}-from`}
                  className='text-xs font-semibold text-[var(--ins-muted)]'
                >
                  {t('Start date')}
                </Label>
                <Input
                  id={`${id}-from`}
                  type='text'
                  inputMode='numeric'
                  placeholder='YYYY-MM-DD'
                  value={draftFrom}
                  aria-invalid={Boolean(draftFrom) && !start}
                  onChange={(event) => setDraftFrom(event.target.value)}
                  className='h-[34px] tabular-nums'
                />
              </div>
              <div className='grid gap-1.5'>
                <Label
                  htmlFor={`${id}-to`}
                  className='text-xs font-semibold text-[var(--ins-muted)]'
                >
                  {t('End date')}
                </Label>
                <Input
                  id={`${id}-to`}
                  type='text'
                  inputMode='numeric'
                  placeholder='YYYY-MM-DD'
                  value={draftTo}
                  aria-invalid={Boolean(draftTo) && !end}
                  onChange={(event) => setDraftTo(event.target.value)}
                  className='h-[34px] tabular-nums'
                />
              </div>
              {!valid && (
                <p className='insights-danger m-0 text-xs' role='alert'>
                  {t('Choose a valid date range ending on or before today.')}
                </p>
              )}
            </div>

            <div className='mt-4 flex justify-end gap-2'>
              <Button
                type='button'
                variant='ghost'
                size='sm'
                onClick={() => setOpen(false)}
              >
                {t('Cancel')}
              </Button>
              <Button
                type='button'
                size='sm'
                disabled={!valid}
                onClick={() => applyRange(draftFrom, draftTo)}
              >
                {t('Apply')}
              </Button>
            </div>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  )
}

export function InsightsMonthPicker(props: {
  label: string
  value: string
  min: string
  max: string
  onChange: (month: string) => void
  className?: string
}) {
  const { i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const isZh = Boolean(locale?.startsWith('zh'))
  const [open, setOpen] = useState(false)
  const [year, setYear] = useState(() => Number(props.value.slice(0, 4)))
  const minYear = Number(props.min.slice(0, 4))
  const maxYear = Number(props.max.slice(0, 4))

  const formatTriggerMonth = (ym: string) => {
    const y = ym.slice(0, 4)
    const m = Number(ym.slice(5, 7))
    if (isZh) return `${y}年${String(m).padStart(2, '0')}月`
    const dt = new Date(Date.UTC(Number(y), m - 1, 15))
    return new Intl.DateTimeFormat(locale, {
      year: 'numeric',
      month: 'short',
      timeZone: 'UTC',
    }).format(dt)
  }

  const formatCellMonth = (monthIndex: number) => {
    if (isZh) return `${monthIndex + 1}月`
    const dt = new Date(Date.UTC(year, monthIndex, 15))
    return new Intl.DateTimeFormat(locale, {
      month: 'short',
      timeZone: 'UTC',
    }).format(dt)
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        if (next) setYear(Number(props.value.slice(0, 4)))
      }}
    >
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='outline'
            aria-label={props.label}
            className={cn(
              'h-[34px] min-w-[164px] justify-start gap-2 rounded-lg border-[var(--ins-border)] bg-[var(--ins-surface)] px-3 text-sm font-medium text-[var(--ins-ink)] shadow-[var(--ins-shadow-sm)] hover:border-[var(--ins-border-strong)] hover:bg-[var(--ins-surface-subtle)]',
              props.className
            )}
          />
        }
      >
        <CalendarDays
          aria-hidden='true'
          className='size-4 shrink-0 text-[var(--ins-muted)]'
        />
        <span className='tabular-nums'>{formatTriggerMonth(props.value)}</span>
        <ChevronDown
          aria-hidden='true'
          className='ml-auto size-4 shrink-0 text-[var(--ins-muted)]'
        />
      </PopoverTrigger>
      <PopoverContent
        align='start'
        className='w-72 gap-0 overflow-hidden rounded-xl border border-[var(--ins-border)] bg-[var(--ins-surface)] p-0 shadow-lg ring-0'
      >
        <div className='flex items-center justify-between border-b border-[var(--ins-border)] px-3 py-2.5'>
          <Button
            type='button'
            variant='ghost'
            size='icon-sm'
            aria-label={isZh ? '上一年' : 'Previous year'}
            disabled={year <= minYear}
            onClick={() => setYear((current) => current - 1)}
          >
            <ChevronLeft aria-hidden='true' className='size-4' />
          </Button>
          <span className='text-sm font-semibold tabular-nums'>
            {isZh ? `${year}年` : year}
          </span>
          <Button
            type='button'
            variant='ghost'
            size='icon-sm'
            aria-label={isZh ? '下一年' : 'Next year'}
            disabled={year >= maxYear}
            onClick={() => setYear((current) => current + 1)}
          >
            <ChevronRight aria-hidden='true' className='size-4' />
          </Button>
        </div>
        <div className='grid grid-cols-3 gap-2 p-3'>
          {Array.from({ length: 12 }, (_, index) => {
            const month = `${year}-${String(index + 1).padStart(2, '0')}`
            const selected = props.value === month
            const disabled = month < props.min || month > props.max
            return (
              <Button
                key={month}
                type='button'
                size='sm'
                variant={selected ? 'default' : 'ghost'}
                aria-label={formatTriggerMonth(month)}
                aria-pressed={selected}
                disabled={disabled}
                className={cn(
                  'h-8 rounded-md text-xs font-medium tabular-nums',
                  selected
                    ? 'bg-[var(--ins-primary)] text-[var(--ins-primary-foreground)] hover:bg-[var(--ins-primary-hover)]'
                    : 'text-[var(--ins-ink)] hover:bg-[var(--ins-surface-subtle)]'
                )}
                onClick={() => {
                  props.onChange(month)
                  setOpen(false)
                }}
              >
                {formatCellMonth(index)}
              </Button>
            )
          })}
        </div>
      </PopoverContent>
    </Popover>
  )
}
