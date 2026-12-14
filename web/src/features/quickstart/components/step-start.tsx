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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'

import { categorizeModels } from '../catalog-helpers'
import type {
  QuickstartAgent,
  QuickstartAgentForm,
  QuickstartTip,
} from '../types'
import { CodeSnippet } from './code-snippet'

interface StepStartProps {
  agent: QuickstartAgent
  form: QuickstartAgentForm
  availableModels: string[]
  modelsLoading: boolean
  tips: QuickstartTip[]
}

export function StepStart(props: StepStartProps) {
  const { t } = useTranslation()
  const { copyToClipboard } = useCopyToClipboard({ notify: true })

  const agent = props.agent
  const form = props.form

  const launchText =
    agent.launch_hint?.[form.id] ||
    (agent.launch_hint ? Object.values(agent.launch_hint)[0] : '') ||
    t('Open your client and start chatting')

  const isCommandLaunch = Boolean(
    agent.launch_command_forms?.includes(form.id)
  )

  const grouped = useMemo(
    () => categorizeModels(props.availableModels),
    [props.availableModels]
  )

  const modelRows = useMemo(
    () =>
      [
        { label: t('Primary coding'), items: grouped.coding },
        { label: t('Deep reasoning'), items: grouped.reasoning },
        { label: t('Fast & lightweight'), items: grouped.fast },
        { label: t('Other available'), items: grouped.other },
      ].filter((row) => row.items.length > 0),
    [grouped, t]
  )

  return (
    <section className='bg-card overflow-hidden rounded-2xl border shadow-xs'>
      <div className='bg-muted/35 flex flex-wrap items-center justify-between gap-3 border-b px-5 py-4'>
        <div className='flex items-center gap-3'>
          <span className='bg-primary text-primary-foreground flex size-7 shrink-0 items-center justify-center rounded-full text-xs font-bold'>
            3
          </span>
          <div>
            <h2 className='text-foreground text-base font-semibold'>
              {t('Start using & Tips')}
            </h2>
            <p className='text-muted-foreground text-xs'>
              {t(
                'Launch the client for your first prompt, plus quick model copy and everyday tips.'
              )}
            </p>
          </div>
        </div>
        <Badge variant='secondary' className='font-medium'>
          {t('Ready to go')}
        </Badge>
      </div>

      <div className='space-y-5 p-5'>
        {/* Launch + First prompts */}
        <div className='grid gap-3 md:grid-cols-2'>
          <div className='bg-muted/40 space-y-2.5 rounded-xl border p-4'>
            <div className='text-foreground text-xs font-semibold'>
              {t('Launch {{agent}} now', { agent: agent.name })}
            </div>
            {isCommandLaunch ? (
              <CodeSnippet
                title={t('Run in your project directory')}
                displayCode={launchText}
              />
            ) : (
              <p className='text-muted-foreground text-xs leading-relaxed'>
                {launchText}
              </p>
            )}
          </div>

          <div className='bg-muted/40 space-y-2.5 rounded-xl border p-4'>
            <div className='text-foreground text-xs font-semibold'>
              {t('Try your first prompt')}
            </div>
            <div className='space-y-2'>
              {(agent.prompts ?? []).map((prompt) => (
                <div
                  key={prompt}
                  className='bg-card flex items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs'
                >
                  <span className='text-foreground'>“{prompt}”</span>
                  <CopyButton
                    value={prompt}
                    notify
                    variant='outline'
                    size='sm'
                    className='h-6 px-2 text-xs'
                  >
                    <span>{t('Copy')}</span>
                  </CopyButton>
                </div>
              ))}
            </div>
          </div>
        </div>

        {/* Available models quick-copy */}
        <div className='space-y-2'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <span className='text-muted-foreground text-xs font-medium'>
              {t('Your available models (click a model name to copy)')}
            </span>
            <span className='text-muted-foreground text-xs'>
              {props.modelsLoading
                ? t('Loading...')
                : t('{{count}} models available', {
                    count: props.availableModels.length,
                  })}
            </span>
          </div>
          {modelRows.length > 0 ? (
            <div className='bg-muted/40 space-y-2.5 rounded-xl border p-4'>
              {modelRows.map((row) => (
                <div
                  key={row.label}
                  className='flex flex-wrap items-center gap-1.5'
                >
                  <span className='text-muted-foreground min-w-20 text-xs font-medium'>
                    {row.label}
                  </span>
                  {row.items.slice(0, 16).map((model) => (
                    <button
                      key={model}
                      type='button'
                      onClick={() => copyToClipboard(model)}
                      className='bg-card text-foreground hover:border-primary hover:bg-primary/10 hover:text-primary rounded-md border px-2 py-0.5 font-mono text-xs transition-colors'
                    >
                      {model}
                    </button>
                  ))}
                  {row.items.length > 16 && (
                    <span className='text-muted-foreground text-xs'>
                      +{row.items.length - 16}
                    </span>
                  )}
                </div>
              ))}
            </div>
          ) : (
            <div className='bg-muted/40 text-muted-foreground rounded-xl border px-4 py-3 text-xs'>
              {props.modelsLoading
                ? t('Loading available models...')
                : t('No models found for your current account.')}
            </div>
          )}
        </div>

        {/* Simple Tips */}
        {props.tips.length > 0 && (
          <div className='space-y-2'>
            <div className='text-muted-foreground text-xs font-medium'>
              {t('Quick Tips')}
            </div>
            <div className='grid gap-3 md:grid-cols-3'>
              {props.tips.map((tip) => (
                <div
                  key={tip.title}
                  className='bg-muted/40 rounded-xl border px-4 py-3'
                >
                  <div className='text-foreground text-xs font-semibold'>
                    {tip.title}
                  </div>
                  <p className='text-muted-foreground mt-1 text-xs leading-relaxed'>
                    {tip.description}
                  </p>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    </section>
  )
}
