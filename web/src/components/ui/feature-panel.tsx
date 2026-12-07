import type { ComponentProps } from 'react'
import { cn } from '../../lib'
import type { FeatureTone } from '../../lib/featureTheme'

type Props = ComponentProps<'section'> & { tone?: FeatureTone; surface?: 'plain' | 'tint' }

/** Shared surface for dashboard cards, forms and future features; no data fetching. */
export function FeaturePanel({ tone, surface = 'tint', className, ...props }: Props) {
  return <section {...props} data-tone={tone} data-surface={surface} className={cn('feature-panel', className)} />
}
