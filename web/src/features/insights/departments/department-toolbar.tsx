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
import { useId, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import dayjs from '@/lib/dayjs'

import type {
  DepartmentFilters,
  Granularity,
  InsightsBootstrap,
} from '../types'
import {
  clampDepartmentStart,
  HISTORY_START,
  MIN_DEPARTMENT_DATE,
  UNASSIGNED,
} from './analytics'

export function DepartmentToolbar(props: {
  bootstrap: InsightsBootstrap
  filters: DepartmentFilters
  invalidDates: boolean
  onChange: (changes: Partial<DepartmentFilters>) => void
}) {
  const { t } = useTranslation()
  const id = useId()
  const today = props.bootstrap.today
  const historyStart = clampDepartmentStart(HISTORY_START, today)
  const presets = [
    {
      label: t('Last 7 days'),
      from: dayjs(today).subtract(6, 'day').format('YYYY-MM-DD'),
    },
    {
      label: t('Last 30 days'),
      from: dayjs(today).subtract(29, 'day').format('YYYY-MM-DD'),
    },
    {
      label: t('This year'),
      from: dayjs(today).startOf('year').format('YYYY-MM-DD'),
    },
    {
      label: t('All data since {{date}}', { date: historyStart }),
      from: historyStart,
    },
  ]
  const departmentOptions = useMemo(
    () =>
      props.bootstrap.departments.map((department) =>
        department.value === UNASSIGNED
          ? { ...department, label: t('Unassigned') }
          : department
      ),
    [props.bootstrap.departments, t]
  )
  const modelOptions = useMemo(
    () =>
      props.bootstrap.models.map((model) => ({
        value: model.id,
        label: model.name,
        hint: model.platform,
      })),
    [props.bootstrap.models]
  )

  return (
    <section className='insights-filter-toolbar space-y-3'>
      <div className='grid gap-3 sm:grid-cols-2 xl:grid-cols-4'>
        <div className='min-w-0 space-y-1.5'>
          <Label
            htmlFor={`${id}-from`}
            className='text-muted-foreground text-xs font-semibold'
          >
            {t('Start date')}
          </Label>
          <Input
            id={`${id}-from`}
            type='date'
            min={MIN_DEPARTMENT_DATE}
            max={today}
            value={props.filters.from}
            aria-invalid={props.invalidDates || undefined}
            aria-describedby={
              props.invalidDates ? `${id}-dates-error` : undefined
            }
            onChange={(event) => props.onChange({ from: event.target.value })}
            className='h-[34px]'
          />
        </div>
        <div className='min-w-0 space-y-1.5'>
          <Label
            htmlFor={`${id}-to`}
            className='text-muted-foreground text-xs font-semibold'
          >
            {t('End date')}
          </Label>
          <Input
            id={`${id}-to`}
            type='date'
            min={MIN_DEPARTMENT_DATE}
            max={today}
            value={props.filters.to}
            aria-invalid={props.invalidDates || undefined}
            aria-describedby={
              props.invalidDates ? `${id}-dates-error` : undefined
            }
            onChange={(event) => props.onChange({ to: event.target.value })}
            className='h-[34px]'
          />
        </div>
        <div className='min-w-0 space-y-1.5'>
          <Label
            htmlFor={`${id}-departments`}
            className='text-muted-foreground text-xs font-semibold'
          >
            {t('Departments')}
          </Label>
          <MultiSelect
            id={`${id}-departments`}
            options={departmentOptions}
            selected={props.filters.departments}
            onChange={(departments) => props.onChange({ departments })}
            placeholder={t('All departments')}
            inputLabel={t('Departments')}
            searchLabels
            maxVisibleChips={2}
          />
        </div>
        <div className='min-w-0 space-y-1.5'>
          <Label
            htmlFor={`${id}-models`}
            className='text-muted-foreground text-xs font-semibold'
          >
            {t('Models')}
          </Label>
          <MultiSelect
            id={`${id}-models`}
            options={modelOptions}
            selected={props.filters.models}
            onChange={(models) => props.onChange({ models })}
            placeholder={t('All models')}
            inputLabel={t('Models')}
            searchLabels
            maxVisibleChips={2}
          />
        </div>
      </div>
      {props.invalidDates && (
        <p
          id={`${id}-dates-error`}
          className='insights-danger text-sm'
          role='alert'
        >
          {t('Choose a valid date range ending on or before today.')}
        </p>
      )}
      <div className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap gap-2'>
          {presets.map((preset) => {
            const selected =
              props.filters.from === preset.from && props.filters.to === today
            return (
              <Button
                key={preset.label}
                type='button'
                variant={selected ? 'secondary' : 'outline'}
                size='sm'
                aria-pressed={selected}
                className={
                  selected
                    ? 'border-[var(--ins-primary)] bg-[var(--ins-primary-soft)] text-[var(--ins-primary)] hover:bg-[var(--ins-primary-soft)]'
                    : undefined
                }
                onClick={() =>
                  props.onChange({ from: preset.from, to: today })
                }
              >
                {preset.label}
              </Button>
            )
          })}
        </div>
        <ToggleGroup
          variant='outline'
          size='sm'
          value={[props.filters.granularity]}
          aria-label={t('Granularity')}
          onValueChange={([granularity]) => {
            if (granularity) {
              props.onChange({ granularity: granularity as Granularity })
            }
          }}
        >
          <ToggleGroupItem value='day'>{t('By day')}</ToggleGroupItem>
          <ToggleGroupItem value='week'>{t('By week')}</ToggleGroupItem>
          <ToggleGroupItem value='month'>{t('By month')}</ToggleGroupItem>
        </ToggleGroup>
      </div>
    </section>
  )
}
