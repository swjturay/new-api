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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useId, useState } from 'react'
import { Controller, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { INSIGHTS_QUERY_KEY, saveCostMonth, stopCostContribution } from '../api'
import { InsightsSelect } from '../components/insights-select'
import { paymentLabel, savingsColor, usdFormatter } from './cost-display'
import {
  COST_PAYMENT_METHODS,
  type CostAccountItem,
  type CostContributor,
  type CostMonthRecord,
} from './types'

const actualCostSchema = z
  .string()
  .trim()
  .refine(
    (amount) =>
      amount === '' ||
      (/^\d+(\.\d{1,2})?$/.test(amount) && Number.isFinite(Number(amount)))
  )

export function CostAccountDialog(props: {
  account: CostAccountItem
  month: string
  enabled: boolean
  contributors: CostContributor[]
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const money = usdFormatter(locale)
  const id = useId()
  const client = useQueryClient()
  const account = props.account
  const [confirmStop, setConfirmStop] = useState(false)
  const locked = Boolean(
    account.deleted_month && account.deleted_month < props.month
  )
  const schema = z.object({
    contributor: z.string().regex(/^[1-9]\d*$/, t('Select a contributor.')),
    payment_method: z.enum(COST_PAYMENT_METHODS),
    actual_cost: actualCostSchema,
    notes: z.string(),
  })
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: {
      contributor: account.contributor ? String(account.contributor.id) : '',
      payment_method: account.payment_method || 'subscription',
      actual_cost: account.actual_cost ?? '',
      notes: account.notes,
    },
  })
  const actualCost = useWatch({
    control: form.control,
    name: 'actual_cost',
  }).trim()
  const preview =
    actualCost && actualCostSchema.safeParse(actualCost).success
      ? Number(account.platform_cost) - Number(actualCost)
      : null

  const settle = () =>
    client.invalidateQueries({ queryKey: INSIGHTS_QUERY_KEY })
  const save = useMutation({
    mutationFn: (record: CostMonthRecord) =>
      saveCostMonth(account.account_key, props.month, record),
    onSuccess: props.onClose,
    onSettled: settle,
    meta: { errorToast: false },
  })
  const stop = useMutation({
    mutationFn: () => stopCostContribution(account.account_key, props.month),
    onSuccess: props.onClose,
    onSettled: settle,
    meta: { errorToast: false },
  })
  const pending = save.isPending || stop.isPending
  const contributors = new Map(
    props.contributors.map((person) => [person.id, person])
  )
  if (account.contributor && !contributors.has(account.contributor.id)) {
    contributors.set(account.contributor.id, account.contributor)
  }

  return (
    <Dialog
      open={props.enabled}
      onOpenChange={(open) => {
        if (!open && !pending) props.onClose()
      }}
    >
      <DialogContent showCloseButton={false} className='sm:max-w-xl'>
        <DialogHeader>
          <DialogTitle>
            {account.registered
              ? t('Edit monthly cost')
              : t('Register account')}
          </DialogTitle>
          <DialogDescription>
            {account.name} · {account.platform} · {props.month}
          </DialogDescription>
        </DialogHeader>
        <form
          className='grid gap-4'
          onSubmit={form.handleSubmit((values) => {
            if (!props.enabled || locked || pending) return
            save.mutate({
              contributor_user_id: Number(values.contributor),
              payment_method: values.payment_method,
              actual_cost: values.actual_cost || null,
              notes: values.notes,
            })
          })}
        >
          <div className='bg-muted/50 grid grid-cols-2 gap-3 rounded-lg p-3'>
            <div>
              <div className='text-muted-foreground text-xs'>
                {t('Estimated price')}
              </div>
              <strong>{money(account.platform_cost)}</strong>
            </div>
            <div>
              <div className='text-muted-foreground text-xs'>
                {t('Cost savings')}
              </div>
              <strong className={cn('tabular-nums', savingsColor(preview))}>
                {preview === null ? '—' : money(preview)}
              </strong>
            </div>
          </div>
          <fieldset disabled={locked || pending} className='grid min-w-0 gap-4'>
            <div className='grid gap-2'>
              <Label htmlFor={`${id}-contributor`}>{t('Contributor')}</Label>
              <Controller
                control={form.control}
                name='contributor'
                render={({ field, fieldState }) => (
                  <Combobox
                    id={`${id}-contributor`}
                    value={field.value}
                    onValueChange={(value) => field.onChange(value ?? '')}
                    onBlur={field.onBlur}
                    aria-invalid={fieldState.invalid}
                    disabled={locked || pending}
                    aria-describedby={
                      fieldState.invalid ? `${id}-contributor-error` : undefined
                    }
                    options={Array.from(contributors.values(), (person) => ({
                      value: String(person.id),
                      label: [
                        person.name,
                        person.department,
                        person.deleted && t('Deleted'),
                      ]
                        .filter(Boolean)
                        .join(' · '),
                    }))}
                  />
                )}
              />
              {form.formState.errors.contributor && (
                <p
                  id={`${id}-contributor-error`}
                  role='alert'
                  className='text-destructive text-xs'
                >
                  {form.formState.errors.contributor.message}
                </p>
              )}
            </div>
            <Controller
              control={form.control}
              name='payment_method'
              render={({ field }) => (
                <InsightsSelect
                  label={t('Payment method')}
                  value={field.value}
                  items={COST_PAYMENT_METHODS.map((value) => ({
                    value,
                    label: paymentLabel(t, value),
                  }))}
                  onChange={field.onChange}
                />
              )}
            />
            <div className='grid gap-2'>
              <Label htmlFor={`${id}-actual`}>{t('Actual cost (USD)')}</Label>
              <Input
                id={`${id}-actual`}
                inputMode='decimal'
                aria-invalid={Boolean(form.formState.errors.actual_cost)}
                aria-describedby={`${id}-amount-help`}
                {...form.register('actual_cost')}
              />
              <p
                id={`${id}-amount-help`}
                className={
                  form.formState.errors.actual_cost
                    ? 'text-destructive text-xs'
                    : 'text-muted-foreground text-xs'
                }
                role={form.formState.errors.actual_cost ? 'alert' : undefined}
              >
                {form.formState.errors.actual_cost
                  ? t(
                      'Enter a non-negative USD amount with up to two decimal places.'
                    )
                  : t(
                      'Leave blank if unentered. Use 0.00 to confirm zero cost.'
                    )}
              </p>
              {account.previous_actual_cost !== null && (
                <div className='flex flex-wrap items-center gap-2'>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() => {
                      form.setValue(
                        'actual_cost',
                        account.previous_actual_cost ?? '',
                        { shouldValidate: true, shouldDirty: true }
                      )
                    }}
                  >
                    {t('Use previous month’s amount ({{amount}})', {
                      amount: money(account.previous_actual_cost),
                    })}
                  </Button>
                  {account.previous_actual_cost_month && (
                    <span className='text-muted-foreground text-xs'>
                      {account.previous_actual_cost_month}
                    </span>
                  )}
                </div>
              )}
            </div>
            <div className='grid gap-2'>
              <Label htmlFor={`${id}-notes`}>{t('Notes')}</Label>
              <Textarea
                id={`${id}-notes`}
                rows={3}
                {...form.register('notes')}
              />
            </div>
          </fieldset>
          {locked && (
            <p className='text-muted-foreground text-sm'>
              {t(
                'Archived accounts cannot be changed after their deletion month.'
              )}
            </p>
          )}
          {save.isError && (
            <p role='alert' className='text-destructive text-sm'>
              {getServerErrorMessage(save.error, t('Failed to save'))}
            </p>
          )}
          <DialogFooter className='flex-wrap'>
            {account.registered && (
              <Button
                type='button'
                variant='destructive'
                className='sm:me-auto'
                disabled={locked || pending}
                onClick={() => {
                  stop.reset()
                  setConfirmStop(true)
                }}
              >
                {t('Stop contributing after this month')}
              </Button>
            )}
            <Button
              type='button'
              variant='outline'
              disabled={pending}
              onClick={props.onClose}
            >
              {t('Cancel')}
            </Button>
            <Button type='submit' disabled={locked || pending}>
              {save.isPending ? t('Saving...') : t('Save')}
            </Button>
          </DialogFooter>
        </form>
        <ConfirmDialog
          open={props.enabled && confirmStop}
          onOpenChange={(open) => {
            if (!stop.isPending) setConfirmStop(open)
          }}
          title={t('Stop contributing after this month')}
          desc={t('Exclude {{account}} from cost data after {{month}}?', {
            account: account.name,
            month: props.month,
          })}
          destructive
          isLoading={stop.isPending}
          confirmText={t('Stop contribution')}
          handleConfirm={() => {
            if (props.enabled && !locked && !pending) stop.mutate()
          }}
        >
          {stop.isError && (
            <p role='alert' className='text-destructive text-sm'>
              {getServerErrorMessage(
                stop.error,
                t('Failed to stop contribution')
              )}
            </p>
          )}
        </ConfirmDialog>
      </DialogContent>
    </Dialog>
  )
}
