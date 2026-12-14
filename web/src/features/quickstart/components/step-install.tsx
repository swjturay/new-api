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
import { ArrowUpRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { cn } from '@/lib/utils'

import { getOSDisplayLabel } from '../catalog-helpers'
import type {
  QuickstartAgent,
  QuickstartAgentForm,
  QuickstartOS,
  QuickstartPlatformInstall,
} from '../types'
import { CodeSnippet } from './code-snippet'

interface StepInstallProps {
  agents: QuickstartAgent[]
  selectedAgent: QuickstartAgent
  selectedForm: QuickstartAgentForm
  selectedOS: QuickstartOS
  onSelectAgent: (agentId: string) => void
  onSelectForm: (formId: string) => void
  onSelectOS: (os: QuickstartOS) => void
}

const OS_OPTIONS: { id: QuickstartOS; label: string }[] = [
  { id: 'windows', label: 'Windows' },
  { id: 'macos', label: 'macOS' },
  { id: 'linux', label: 'Linux' },
]

export function StepInstall(props: StepInstallProps) {
  const { t } = useTranslation()
  const agent = props.selectedAgent
  const form = props.selectedForm

  const summaryParts = [agent.name, form.label]
  if (form.needs_os) {
    summaryParts.push(getOSDisplayLabel(props.selectedOS))
  }

  const installInfo: QuickstartPlatformInstall | undefined = form.needs_os
    ? form.by_os?.[props.selectedOS]
    : form.cross_platform

  const installLabel = form.needs_os
    ? t('④ Official installation ({{os}})', {
        os: getOSDisplayLabel(props.selectedOS),
      })
    : t('③ Official installation (Cross-platform)')

  return (
    <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
      <div className='bg-muted/35 flex flex-wrap items-center justify-between gap-3 border-b px-5 py-4'>
        <div className='flex items-center gap-3'>
          <span className='bg-primary text-primary-foreground flex size-7 shrink-0 items-center justify-center rounded-full text-xs font-bold'>
            1
          </span>
          <div>
            <h2 className='text-foreground text-base font-semibold'>
              {t('Choose and install client')}
            </h2>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Pick an Agent and form factor first; operating system is only asked when needed.'
              )}
            </p>
          </div>
        </div>
        <Badge variant='secondary' className='font-medium'>
          {summaryParts.join(' · ')}
        </Badge>
      </div>

      <div className='space-y-5 p-5'>
        {/* 1.1 Select Agent */}
        <div className='space-y-2'>
          <div className='text-muted-foreground text-xs font-medium'>
            {t('① Choose Agent client')}
          </div>
          <div className='grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6'>
            {props.agents.map((item) => {
              const active = item.id === agent.id
              return (
                <button
                  key={item.id}
                  type='button'
                  onClick={() => props.onSelectAgent(item.id)}
                  aria-pressed={active}
                  className={cn(
                    'flex min-w-0 flex-col gap-0.5 rounded-xl border px-3 py-2.5 text-left transition-colors',
                    active
                      ? 'border-primary bg-primary/10 ring-primary ring-1'
                      : 'border-border bg-card hover:bg-muted/60'
                  )}
                >
                  <span className='text-foreground truncate text-sm font-semibold'>
                    {item.name}
                  </span>
                  <span className='text-muted-foreground truncate text-xs'>
                    {item.subtitle}
                  </span>
                </button>
              )
            })}
          </div>
        </div>

        {/* 1.2 Select Form Factor */}
        <div className='space-y-2'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span className='text-muted-foreground text-xs font-medium'>
              {t('② Choose form factor (Desktop / CLI / Plugin)')}
            </span>
            <span className='text-muted-foreground text-xs'>
              {agent.forms.length === 1
                ? t('Single form factor available')
                : t('{{count}} form factors available', {
                    count: agent.forms.length,
                  })}
            </span>
          </div>
          {agent.forms.length === 1 ? (
            <div>
              <Badge variant='secondary' className='px-3 py-1 text-xs'>
                {form.label}
              </Badge>
            </div>
          ) : (
            <ToggleGroup
              aria-label={t('Form factor')}
              variant='outline'
              value={[form.id]}
              onValueChange={([value]) => {
                if (value) props.onSelectForm(value)
              }}
              className='flex-wrap'
            >
              {agent.forms.map((entry) => (
                <ToggleGroupItem key={entry.id} value={entry.id}>
                  {entry.label}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          )}
        </div>

        {/* 1.3 Select OS (only rendered when form.needs_os is true) */}
        {form.needs_os && (
          <div className='space-y-2'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <span className='text-muted-foreground text-xs font-medium'>
                {t('③ Choose operating system')}
              </span>
              <span className='text-muted-foreground text-xs'>
                {t('Auto-detected, switch anytime')}
              </span>
            </div>
            <ToggleGroup
              aria-label={t('Operating system')}
              variant='outline'
              value={[props.selectedOS]}
              onValueChange={([value]) => {
                if (
                  value === 'windows' ||
                  value === 'macos' ||
                  value === 'linux'
                ) {
                  props.onSelectOS(value)
                }
              }}
            >
              {OS_OPTIONS.map((opt) => (
                <ToggleGroupItem key={opt.id} value={opt.id}>
                  {opt.label}
                </ToggleGroupItem>
              ))}
            </ToggleGroup>
          </div>
        )}

        {/* 1.4 Official Install Action */}
        <div className='space-y-2'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span className='text-muted-foreground text-xs font-medium'>
              {installLabel}
            </span>
            {form.source_tag && (
              <Badge variant='outline' className='text-xs font-normal'>
                {form.source_tag}
              </Badge>
            )}
          </div>
          {installInfo && (
            <InstallActionCard
              info={installInfo}
              onSwitchAgent={props.onSelectAgent}
            />
          )}
        </div>
      </div>
    </section>
  )
}

function InstallActionCard(props: {
  info: QuickstartPlatformInstall
  onSwitchAgent: (agentId: string) => void
}) {
  const { t } = useTranslation()
  const info = props.info

  if (info.unsupported) {
    const fallbackAgent = info.fallback_agent
    return (
      <div className='bg-muted/50 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/40 px-4 py-3.5'>
        <div className='space-y-1'>
          <div className='text-foreground text-sm font-semibold'>
            {info.button_label || t('Not officially available on this OS')}
          </div>
          {info.note && (
            <p className='text-muted-foreground text-xs leading-relaxed'>
              {info.note}
            </p>
          )}
        </div>
        {fallbackAgent && (
          <Button
            variant='outline'
            size='sm'
            onClick={() => props.onSwitchAgent(fallbackAgent)}
          >
            {t('Switch to OpenCode')}
          </Button>
        )}
      </div>
    )
  }

  return (
    <div className='space-y-3'>
      {info.button_label && info.url && (
        <div className='bg-muted/40 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3.5'>
          <p className='text-muted-foreground max-w-xl text-xs leading-relaxed'>
            {info.note}
          </p>
          <div className='flex flex-wrap items-center gap-2'>
            <Button
              size='sm'
              render={
                <a href={info.url} target='_blank' rel='noopener noreferrer' />
              }
            >
              <span>{info.button_label}</span>
              <ArrowUpRight className='size-3.5' />
            </Button>
            {info.alt_button && info.alt_url && (
              <Button
                variant='outline'
                size='sm'
                render={
                  <a
                    href={info.alt_url}
                    target='_blank'
                    rel='noopener noreferrer'
                  />
                }
              >
                <span>{info.alt_button}</span>
                <ArrowUpRight className='size-3.5' />
              </Button>
            )}
          </div>
        </div>
      )}

      {info.command && (
        <div className='space-y-2'>
          <CodeSnippet
            title={info.command_title || t('Install command')}
            displayCode={info.command}
            copyValue={info.copy_command || info.command}
          />
          {!info.button_label && (info.note || info.alt_button) && (
            <div className='flex flex-wrap items-center justify-between gap-2'>
              {info.note && (
                <p className='text-muted-foreground text-xs'>{info.note}</p>
              )}
              {info.alt_button && info.alt_url && (
                <Button
                  variant='outline'
                  size='sm'
                  className='h-7 px-2.5 text-xs'
                  render={
                    <a
                      href={info.alt_url}
                      target='_blank'
                      rel='noopener noreferrer'
                    />
                  }
                >
                  <span>{info.alt_button}</span>
                  <ArrowUpRight className='size-3.5' />
                </Button>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
