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
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import dayjs from '@/lib/dayjs'

import { InsightsDateRangePicker } from '../components/insights-date-pickers'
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
      to: today,
    },
    {
      label: t('Last 30 days'),
      from: dayjs(today).subtract(29, 'day').format('YYYY-MM-DD'),
      to: today,
    },
    {
      label: t('This year'),
      from: dayjs(today).startOf('year').format('YYYY-MM-DD'),
      to: today,
    },
    {
      label: t('All data since {{date}}', { date: historyStart }),
      from: historyStart,
      to: today,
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
    <section className='insights-filter-toolbar'>
      <div className='flex flex-wrap items-center gap-2.5'>
        <InsightsDateRangePicker
          from={props.filters.from}
          to={props.filters.to}
          min={MIN_DEPARTMENT_DATE}
          max={today}
          presets={presets}
          onChange={(from, to) => props.onChange({ from, to })}
        />

        <ToggleGroup
          variant='outline'
          size='sm'
          className='h-[34px]'
          value={[props.filters.granularity]}
          aria-label={t('Granularity')}
          onValueChange={([granularity]) => {
            if (granularity) {
              props.onChange({ granularity: granularity as Granularity })
            }
          }}
        >
          <ToggleGroupItem value='day' className='h-[34px] px-3'>
            {t('By day')}
          </ToggleGroupItem>
          <ToggleGroupItem value='week' className='h-[34px] px-3'>
            {t('By week')}
          </ToggleGroupItem>
          <ToggleGroupItem value='month' className='h-[34px] px-3'>
            {t('By month')}
          </ToggleGroupItem>
        </ToggleGroup>

        <div className='min-w-[180px] flex-1 sm:max-w-[260px]'>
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

        <div className='min-w-[180px] flex-1 sm:max-w-[260px]'>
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
          className='insights-danger mt-2 mb-0 text-xs'
          role='alert'
        >
          {t('Choose a valid date range ending on or before today.')}
        </p>
      )}
    </section>
  )
}
