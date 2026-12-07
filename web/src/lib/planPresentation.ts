import type { PublicPlan } from '../api/plans'

export function formatPlanPrice(plan: PublicPlan): string {
  if (plan.id === 'trial') return '$0'
  if (plan.unit_amount == null || !plan.currency) return 'Price at checkout'

  try {
    return new Intl.NumberFormat(undefined, {
      style: 'currency',
      currency: plan.currency,
      maximumFractionDigits: plan.unit_amount % 100 === 0 ? 0 : 2,
    }).format(plan.unit_amount / 100)
  } catch {
    return `${plan.currency} ${(plan.unit_amount / 100).toFixed(2)}`
  }
}
