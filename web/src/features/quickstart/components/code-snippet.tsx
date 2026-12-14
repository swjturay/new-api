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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { cn } from '@/lib/utils'

interface CodeSnippetProps {
  title: string
  displayCode: string
  copyValue?: string
  copyDisabled?: boolean
  headerExtra?: ReactNode
  className?: string
}

export function CodeSnippet(props: CodeSnippetProps) {
  const { t } = useTranslation()
  const copyTarget = props.copyValue ?? props.displayCode

  return (
    <div
      className={cn(
        'bg-muted/40 overflow-hidden rounded-xl border',
        props.className
      )}
    >
      <div className='bg-muted/70 flex flex-wrap items-center justify-between gap-2 border-b px-3.5 py-2'>
        <span className='text-muted-foreground text-xs font-medium'>
          {props.title}
        </span>
        <div className='flex items-center gap-1.5'>
          {props.headerExtra}
          <CopyButton
            value={copyTarget}
            disabled={props.copyDisabled || !copyTarget}
            notify
            variant='outline'
            size='sm'
            className='bg-background h-7 px-2.5 text-xs'
          >
            <span>{t('Copy')}</span>
          </CopyButton>
        </div>
      </div>
      <pre className='text-foreground m-0 overflow-x-auto px-3.5 py-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap'>
        {props.displayCode}
      </pre>
    </div>
  )
}
