import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, useEffect, useRef } from 'react'
import { useLocation } from 'react-router-dom'
import { Check } from 'lucide-react'
import { settingsApi } from '../../api/settings'
import { TagInput } from '../../components/TagInput'
import { SearchTargetList } from '../../components/SearchTargetList'
import { Button } from '../../components/Button'
import { PageHeader } from '../../components/shell/PageHeader'
import { SettingsSection } from '../../components/settings/settings-ui'
import type { SearchTarget, WorkPreferences } from '../../types'
import { cn } from '../../lib'
import { TargetRoleList } from '../../components/settings/TargetRoleList'
import { useGeneralSettings } from '../../hooks/useGeneralSettings'
import { useAuth } from '../../contexts/AuthContext'
import { clearPreferencesDraft, restorePreferencesDraft, savePreferencesDraft } from '../../state/preferencesDraft'

function Radio({ label, checked, onChange }: { label: string; checked: boolean; onChange: () => void }) {
  return (
    <label className="flex items-center gap-2.5 cursor-pointer select-none min-h-[44px] sm:min-h-0">
      <input type="radio" checked={checked} onChange={onChange} className="accent-[var(--color-accent)]" />
      <span className="text-sm text-[var(--color-text-muted)]">{label}</span>
    </label>
  )
}

const DATE_FILTER_KEYS = ['all_time', 'month', 'week', 'hours_24'] as const
type DateFilterKey = typeof DATE_FILTER_KEYS[number]

function pickDateFilter(d: WorkPreferences['date_filters']): DateFilterKey {
  if (d?.hours_24) return 'hours_24'
  if (d?.week) return 'week'
  if (d?.month) return 'month'
  if (d?.all_time) return 'all_time'
  return 'week'
}

function dateFilterRecord(key: DateFilterKey): WorkPreferences['date_filters'] {
  return {
    all_time: key === 'all_time',
    month: key === 'month',
    week: key === 'week',
    hours_24: key === 'hours_24',
  }
}

function Checkbox({ label, checked, onChange }: { label: string; checked: boolean; onChange: (v: boolean) => void }) {
  return (
    <label className="flex items-center gap-2.5 cursor-pointer select-none min-h-[44px] sm:min-h-0">
      <button
        type="button"
        role="checkbox"
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className={cn(
          'w-4 h-4 rounded border flex items-center justify-center transition-colors shrink-0',
          checked ? 'bg-[var(--color-accent)] border-[var(--color-accent)]' : 'border-[var(--color-border)]',
        )}
      >
        {checked && <Check size={10} strokeWidth={3} className="text-white" />}
      </button>
      <span className="text-sm text-[var(--color-text-muted)]">{label}</span>
    </label>
  )
}

const DEFAULT_TARGET: SearchTarget = { location: '', remote: true, hybrid: true, onsite: false }

const DEFAULT: WorkPreferences = {
  experience_level: { entry: true, associate: true, mid_senior_level: true, senior: true },
  job_types: { full_time: true },
  date_filters: { week: true },
  positions: [],
  search_targets: [DEFAULT_TARGET],
  company_blacklist: [], title_blacklist: [], location_blacklist: [],
}

function normalizePrefs(p: WorkPreferences): WorkPreferences {
  const dateKey = pickDateFilter(p.date_filters)
  // The server supplies stable IDs, including for migrated legacy positions.
  const withDate = { ...p, date_filters: dateFilterRecord(dateKey), target_roles: p.target_roles ?? [], target_role_limit: p.target_role_limit ?? 2 }
  if (withDate.search_targets?.length) return withDate
  if (withDate.locations?.length) {
    return {
      ...withDate,
      search_targets: withDate.locations.map(loc => ({
        location: loc,
        remote: withDate.remote ?? false,
        hybrid: withDate.hybrid ?? false,
        onsite: withDate.onsite ?? false,
      })),
    }
  }
  return {
    ...withDate,
    search_targets: [{
      location: '',
      remote: withDate.remote ?? true,
      hybrid: withDate.hybrid ?? true,
      onsite: withDate.onsite ?? false,
    }],
  }
}

function formatLabel(key: string): string {
  return key.replace(/_/g, ' ').replace(/\b\w/g, c => c.toUpperCase())
}

export function Preferences() {
  const qc = useQueryClient()
  const { user } = useAuth()
  const { hash } = useLocation()
  const { data, isFetching } = useQuery({ queryKey: ['settings-preferences'], queryFn: settingsApi.preferences.get })
  const [form, setForm] = useState<WorkPreferences>(DEFAULT)
  const [saved, setSaved] = useState(false)
  const [attachmentsBusy, setAttachmentsBusy] = useState(false)
  const [preferencesReady, setPreferencesReady] = useState(false)
  const initialized = useRef(false)
  const originalPreferences = useRef<WorkPreferences | undefined>(undefined)
  const serverRoleStructure = useRef('')
  const { data: generalSettings } = useGeneralSettings()

  useEffect(() => {
    if (!data) return
    if (!initialized.current && isFetching) return
    const structure = JSON.stringify(data.target_roles?.map(r => [r.id, r.title]))
    const previousStructure = serverRoleStructure.current
    if (!initialized.current) { initialized.current = true; originalPreferences.current = normalizePrefs(data); serverRoleStructure.current = structure; setForm(normalizePrefs(user ? restorePreferencesDraft(user.id, data) : data)); setPreferencesReady(true) }
    else setForm(f => {
      const localStructure = JSON.stringify(f.target_roles?.map(r => [r.id, r.title]))
      if (structure === previousStructure) {
        // Attachment completions may refresh while role titles or filters have
        // unsaved edits. Merge only the authoritative document slots/revision.
        const live = new Map(data.target_roles?.map(r => [r.id, r]))
        return { ...f, target_role_limit: data.target_role_limit, target_role_unlimited: data.target_role_unlimited, target_role_plan: data.target_role_plan, target_roles_revision: data.target_roles_revision, target_roles: f.target_roles?.map(r => live.has(r.id) ? { ...r, resume_version_id: live.get(r.id)?.resume_version_id, cover_version_id: live.get(r.id)?.cover_version_id } : r) }
      }
      if (localStructure === previousStructure) {
        serverRoleStructure.current = structure
        return { ...f, target_roles: data.target_roles, positions: data.positions, target_roles_revision: data.target_roles_revision, target_role_limit: data.target_role_limit, target_role_unlimited: data.target_role_unlimited, target_role_plan: data.target_role_plan }
      }
      return { ...f, target_role_limit: data.target_role_limit, target_role_unlimited: data.target_role_unlimited, target_role_plan: data.target_role_plan }
    })
  }, [data, isFetching, user])

  async function refreshRoleDocuments() {
    const latest = await settingsApi.preferences.get()
    serverRoleStructure.current = JSON.stringify(latest.target_roles?.map(r => [r.id, r.title]))
    setForm(f => ({ ...f, target_roles: latest.target_roles ?? [], positions: latest.positions ?? [], target_roles_revision: latest.target_roles_revision, target_role_limit: latest.target_role_limit, target_role_unlimited: latest.target_role_unlimited, target_role_plan: latest.target_role_plan }))
    qc.setQueryData(['settings-preferences'], latest)
  }

  async function persistPreferences() {
    await settingsApi.preferences.set(form)
    const latest = await settingsApi.preferences.get()
    originalPreferences.current = normalizePrefs(latest)
    serverRoleStructure.current = JSON.stringify(latest.target_roles?.map(r => [r.id, r.title]))
    setForm(f => ({ ...f, target_roles: latest.target_roles ?? [], positions: latest.positions ?? [], target_roles_revision: latest.target_roles_revision, target_role_limit: latest.target_role_limit, target_role_unlimited: latest.target_role_unlimited, target_role_plan: latest.target_role_plan }))
    qc.setQueryData(['settings-preferences'], latest)
    if (user) clearPreferencesDraft(user.id)
    return latest
  }

  async function persistForGeneration() {
    const latest = await settingsApi.preferences.get()
    await settingsApi.preferences.set({ ...latest, target_roles: form.target_roles, positions: form.positions, target_roles_revision: form.target_roles_revision })
    const savedRoles = await settingsApi.preferences.get()
    serverRoleStructure.current = JSON.stringify(savedRoles.target_roles?.map(r => [r.id, r.title]))
    const draft = { ...form, target_roles: savedRoles.target_roles, positions: savedRoles.positions, target_roles_revision: savedRoles.target_roles_revision, target_role_limit: savedRoles.target_role_limit, target_role_unlimited: savedRoles.target_role_unlimited, target_role_plan: savedRoles.target_role_plan }
    if (user) savePreferencesDraft(user.id, draft, originalPreferences.current)
    setForm(draft)
    qc.setQueryData(['settings-preferences'], savedRoles)
    return savedRoles
  }

  useEffect(() => {
    if (!data || !preferencesReady || !hash.startsWith('#target-role-')) return
    const element = document.getElementById(decodeURIComponent(hash.slice(1)))
    if (!element) return
    element.scrollIntoView?.({ block: 'center' })
    const animation = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? undefined : element.animate?.([{ outline: '2px solid var(--color-accent)' }, { outline: '2px solid transparent' }], { duration: 1600 })
    return () => animation?.cancel()
  }, [data, hash, preferencesReady])

  const save = useMutation({
    mutationFn: persistPreferences,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['settings-preferences'], refetchType: 'none' })
      setSaved(true)
      setTimeout(() => setSaved(false), 2000)
    },
  })

  function toggle<K extends 'experience_level' | 'job_types'>(section: K, key: string) {
    setForm(f => ({ ...f, [section]: { ...f[section], [key]: !((f[section] as Record<string, boolean>)[key]) } }))
  }

  const selectedDateFilter = pickDateFilter(form.date_filters)
  const targets = form.search_targets?.length ? form.search_targets : [DEFAULT_TARGET]

  return (
    <div className="space-y-6">
      <PageHeader
        title="Preferences"
        description="Target roles, locations, and filters used when searching job boards."
      />

      <SettingsSection title="Target roles">
        <TargetRoleList preferences={form} policies={generalSettings?.document_policies} disabled={!preferencesReady || save.isPending} onBusyChange={setAttachmentsBusy}
          onChange={roles => { setSaved(false); setForm(f => ({ ...f, target_roles: roles, positions: roles.map(r => r.title) })) }}
          persist={persistPreferences} persistForGeneration={persistForGeneration} refresh={refreshRoleDocuments} />
      </SettingsSection>

      <SettingsSection title="Search targets" description="Location searches and work arrangements per region.">
        <p className="text-xs text-[var(--color-text-dim)] -mt-2 mb-2">Location searches</p>
        <SearchTargetList targets={targets} onChange={search_targets => setForm(f => ({ ...f, search_targets }))} />
      </SettingsSection>

      <SettingsSection title="Experience level" description="Filters LinkedIn search (Seek matches by title after search).">
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2">
          {(['internship', 'entry', 'associate', 'mid_senior_level', 'senior', 'director', 'executive'] as const).map(k => (
            <Checkbox
              key={k}
              label={formatLabel(k)}
              checked={(form.experience_level as Record<string, boolean>)?.[k] ?? false}
              onChange={() => toggle('experience_level', k)}
            />
          ))}
        </div>
      </SettingsSection>

      <SettingsSection title="Job types">
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2">
          {(['full_time', 'contract', 'part_time', 'temporary', 'internship', 'volunteer', 'other'] as const).map(k => (
            <Checkbox
              key={k}
              label={formatLabel(k)}
              checked={(form.job_types as Record<string, boolean>)?.[k] ?? false}
              onChange={() => toggle('job_types', k)}
            />
          ))}
        </div>
      </SettingsSection>

      <SettingsSection title="Listing age">
        <div className="flex flex-wrap gap-x-6 gap-y-2">
          {DATE_FILTER_KEYS.map(k => (
            <Radio
              key={k}
              label={formatLabel(k)}
              checked={selectedDateFilter === k}
              onChange={() => setForm(f => ({ ...f, date_filters: dateFilterRecord(k) }))}
            />
          ))}
        </div>
      </SettingsSection>

      <SettingsSection title="Blacklists">
        <div className="space-y-4">
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-1.5">Companies</p>
            <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface-2)] p-2.5 min-h-10">
              <TagInput values={form.company_blacklist ?? []} onChange={v => setForm(f => ({ ...f, company_blacklist: v }))} placeholder="Add company…" />
            </div>
          </div>
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-1.5">Titles</p>
            <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface-2)] p-2.5 min-h-10">
              <TagInput values={form.title_blacklist ?? []} onChange={v => setForm(f => ({ ...f, title_blacklist: v }))} placeholder="Add title…" />
            </div>
          </div>
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-1.5">Locations</p>
            <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface-2)] p-2.5 min-h-10">
              <TagInput values={form.location_blacklist ?? []} onChange={v => setForm(f => ({ ...f, location_blacklist: v }))} placeholder="Add location…" />
            </div>
          </div>
        </div>
      </SettingsSection>

      {save.isError && <p role="alert" className="text-sm text-[var(--color-danger)]">{save.error.message}</p>}
      <Button variant="primary" fullWidth disabled={attachmentsBusy || !preferencesReady} loading={save.isPending} leftIcon={saved ? <Check size={14} /> : undefined} onClick={() => save.mutate()}>
        {saved ? 'Saved' : 'Save changes'}
      </Button>
    </div>
  )
}
