import { useQuery } from '@tanstack/react-query'
import { settingsApi } from '../../api/settings'

const ANSWER_LABELS: Record<string, string> = {
  qualitative: 'Describe the result',
  exact_number: 'Exact number',
  approximate_number: 'Approximate number',
  team_attribution: 'Team result',
  confidential: 'Confidential',
  skip: 'Skip',
  unknown: "I don't know",
}

// Optional suggestions only: nothing here is required to apply, and nothing
// is saved or changes application permissions.
export function ProfileReviewPanel() {
  const { data } = useQuery({ queryKey: ['settings-resume-review'], queryFn: settingsApi.resume.review })
  const prompts = data?.prompts ?? []
  if (prompts.length === 0) return null
  return (
    <section aria-labelledby="profile-review-heading" className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <h2 id="profile-review-heading" className="text-sm font-medium text-[var(--color-text)]">Strengthen your profile (optional)</h2>
      <p className="mt-1 text-xs text-[var(--color-text-dim)]">
        {prompts.length} {prompts.length === 1 ? 'suggestion' : 'suggestions'} found. You can apply without answering any of them.
      </p>
      <ul className="mt-3 space-y-2">
        {prompts.map(p => (
          <li key={p.id} className="rounded-[var(--radius-md)] border border-[var(--color-border)] p-3 text-sm">
            <p className="text-[var(--color-text)]">{p.question}</p>
            <p className="mt-1 text-xs text-[var(--color-text-dim)]">{p.source} · Used for: {p.intended_use}</p>
            {p.answer_kinds && (
              <p className="mt-1 text-xs text-[var(--color-text-dim)]">
                You can answer with: {p.answer_kinds.map(k => ANSWER_LABELS[k] ?? k).join(', ')}.
              </p>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}
