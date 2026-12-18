import { useCallback, useSyncExternalStore } from 'react'
import type { AnswerMeaningConfirmation } from '../api/settings'
import type { ApplicationInputRequest } from '../types'

// Panel visibility, unsent drafts and recent outcomes for the answer queue.
// Drafts persist per signed-in user in sessionStorage so a refresh keeps them
// without sharing them across accounts or browser sessions.

export interface ApplicationInputDraft {
  targets?: string[]
  option?: string
  answer: string
  reuse?: AnswerMeaningConfirmation
}

export type ApplicationInputOutcomeKind = 'continuing' | 'saved' | 'skipped' | 'retried'

export interface ApplicationInputOutcome {
  request: ApplicationInputRequest
  kind: ApplicationInputOutcomeKind
  message?: string
}

type Drafts = Record<string, ApplicationInputDraft>
type Outcomes = Record<string, ApplicationInputOutcome>

const listeners = new Set<() => void>()
let panelOpen = false
let opener: HTMLElement | null = null
const drafts = new Map<string, Drafts>()
const outcomes = new Map<string, Outcomes>()
const emptyOutcomes: Outcomes = {}
let currentUser: string | null = null

const STORAGE_PREFIX = 'jobifai:application-input-drafts:'
const storageKey = (userId: string) => STORAGE_PREFIX + userId

function removeStoredDrafts(keep?: string) {
  try {
    const keys: string[] = []
    for (let i = 0; i < sessionStorage.length; i++) {
      const key = sessionStorage.key(i)
      if (key?.startsWith(STORAGE_PREFIX) && key !== (keep && storageKey(keep))) keys.push(key)
    }
    keys.forEach(k => sessionStorage.removeItem(k))
  } catch { /* Storage may be unavailable. */ }
}
const emit = () => listeners.forEach(l => l())
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

function loadDrafts(userId: string): Drafts {
  let current = drafts.get(userId)
  if (current) return current
  try { current = JSON.parse(sessionStorage.getItem(storageKey(userId)) ?? '{}') as Drafts } catch { current = {} }
  if (!current || typeof current !== 'object') current = {}
  drafts.set(userId, current)
  return current
}

function saveDrafts(userId: string, next: Drafts) {
  drafts.set(userId, next)
  try { sessionStorage.setItem(storageKey(userId), JSON.stringify(next)) } catch { /* Drafts still live in memory. */ }
  emit()
}

export const applicationInputStore = {
  open(from?: HTMLElement | null) {
    opener = from ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null)
    panelOpen = true
    emit()
  },
  close() {
    panelOpen = false
    emit()
  },
  isOpen: () => panelOpen,
  takeOpener() {
    const el = opener
    opener = null
    return el && el.isConnected ? el : null
  },
  isCurrentUser: (userId: string) => currentUser === userId,
  draft: (userId: string, id: string): ApplicationInputDraft | undefined => loadDrafts(userId)[id],
  setDraft(userId: string, id: string, draft: ApplicationInputDraft) {
    saveDrafts(userId, { ...loadDrafts(userId), [id]: draft })
  },
  clearDraft(userId: string, id: string) {
    const current = loadDrafts(userId)
    if (!(id in current)) return
    const next = { ...current }
    delete next[id]
    saveDrafts(userId, next)
  },
  outcomes: (userId: string): Outcomes => outcomes.get(userId) ?? emptyOutcomes,
  setOutcome(userId: string, outcome: ApplicationInputOutcome) {
    outcomes.set(userId, { ...applicationInputStore.outcomes(userId), [outcome.request.id]: outcome })
    emit()
  },
  // Keeps answers that still need an explicit retry; drops finished notices.
  clearFinishedOutcomes(userId: string) {
    const current = applicationInputStore.outcomes(userId)
    const kept = Object.fromEntries(Object.entries(current).filter(([, o]) => o.kind === 'saved'))
    if (Object.keys(kept).length === Object.keys(current).length) return
    outcomes.set(userId, kept)
    emit()
  },
  // A different account signed in: close the queue and drop every other account's data.
  setUser(userId: string | null) {
    if (!userId || userId === currentUser) return
    const switched = currentUser !== null
    currentUser = userId
    for (const key of [...drafts.keys()]) if (key !== userId) drafts.delete(key)
    for (const key of [...outcomes.keys()]) if (key !== userId) outcomes.delete(key)
    removeStoredDrafts(userId)
    if (switched) { panelOpen = false; opener = null }
    emit()
  },
  // Sign-out removes drafts from memory and sessionStorage.
  signOut() {
    removeStoredDrafts()
    applicationInputStore.reset()
  },
  reset() {
    currentUser = null
    panelOpen = false
    opener = null
    drafts.clear()
    outcomes.clear()
    emit()
  },
}

export function useApplicationInputPanelOpen() {
  return useSyncExternalStore(subscribe, applicationInputStore.isOpen)
}

export function useApplicationInputDrafts(userId: string) {
  return useSyncExternalStore(subscribe, () => loadDrafts(userId))
}

export function useApplicationInputDraft(userId: string, id: string) {
  const draft = useSyncExternalStore(subscribe, () => applicationInputStore.draft(userId, id))
  const set = useCallback((next: ApplicationInputDraft) => applicationInputStore.setDraft(userId, id, next), [userId, id])
  return [draft, set] as const
}

export function useApplicationInputOutcomes(userId: string) {
  return useSyncExternalStore(subscribe, () => applicationInputStore.outcomes(userId))
}

export interface ApplicationInputEntry {
  item: ApplicationInputRequest
  outcome?: ApplicationInputOutcome
}

// Server data wins only when it is newer than the local outcome, so a slow
// refetch cannot resurrect an action the user just completed.
export function mergeApplicationInput(items: ApplicationInputRequest[], local: Outcomes): ApplicationInputEntry[] {
  const seen = new Set<string>()
  const merged: ApplicationInputEntry[] = items.map(item => {
    seen.add(item.id)
    const outcome = local[item.id]
    return outcome && outcome.request.revision >= item.revision ? { item: outcome.request, outcome } : { item }
  })
  for (const outcome of Object.values(local)) if (!seen.has(outcome.request.id)) merged.push({ item: outcome.request, outcome })
  return merged
}
