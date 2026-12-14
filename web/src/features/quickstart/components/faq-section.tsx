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
import { useTranslation } from 'react-i18next'

import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'

import type { QuickstartFaq } from '../types'

interface FaqSectionProps {
  faqs: QuickstartFaq[]
}

export function FaqSection(props: FaqSectionProps) {
  const { t } = useTranslation()

  if (props.faqs.length === 0) return null

  return (
    <section className='space-y-2.5 pt-1'>
      <h2 className='text-foreground text-base font-semibold'>
        {t('Frequently Asked Questions (FAQ)')}
      </h2>
      <div className='bg-card rounded-2xl border px-5 shadow-xs'>
        <Accordion>
          {props.faqs.map((item, idx) => (
            <AccordionItem key={item.question} value={`faq-${idx}`}>
              <AccordionTrigger className='py-3.5 text-sm font-medium hover:no-underline'>
                {item.question}
              </AccordionTrigger>
              <AccordionContent className='text-muted-foreground pb-3.5 text-xs leading-relaxed'>
                {item.answer}
              </AccordionContent>
            </AccordionItem>
          ))}
        </Accordion>
      </div>
    </section>
  )
}
