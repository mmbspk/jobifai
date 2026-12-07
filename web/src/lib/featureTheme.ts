/** Presentation only. Routes, permissions and actions remain owned by the app. */
export type FeatureTone = 'lavender' | 'sky' | 'mint' | 'peach' | 'rose'

const featureRoutes: ReadonlyArray<readonly [string, FeatureTone]> = [
  ['/review', 'peach'],
  ['/jobs/applied', 'mint'],
  ['/jobs/skipped', 'peach'],
  ['/jobs/cannot-apply', 'peach'],
  ['/jobs/top-matches', 'lavender'],
  ['/documents', 'rose'],
  ['/generate', 'sky'],
  ['/settings/resume', 'rose'],
  ['/settings/platforms', 'sky'],
  ['/settings/plan', 'mint'],
  ['/settings/usage', 'mint'],
]

/** New features inherit the base palette until they choose a semantic tone. */
export function featureToneForPath(path: string): FeatureTone {
  if (path === '/#logs') return 'sky'
  return featureRoutes.find(([prefix]) => path === prefix || path.startsWith(prefix + '/'))?.[1] ?? 'lavender'
}
