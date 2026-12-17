export type GenerateTab = 'evaluate' | 'resume' | 'cover' | 'questions' | 'apply' | 'salary'
const tabs: GenerateTab[] = ['evaluate', 'resume', 'cover', 'questions', 'apply', 'salary']
export const isGenerateTab = (value: string | null): value is GenerateTab => tabs.includes(value as GenerateTab)
const key = (userId: string) => 'jobifai:generate-tab:' + userId

export function lastGenerateTab(userId?: string): GenerateTab {
  try {
    const saved = userId ? sessionStorage.getItem(key(userId)) : null
    return isGenerateTab(saved) ? saved : 'evaluate'
  } catch { return 'evaluate' }
}

export function rememberGenerateTab(userId: string | undefined, tab: GenerateTab) {
  if (!userId) return
  try { sessionStorage.setItem(key(userId), tab) } catch { /* Navigation works without optional storage. */ }
}
