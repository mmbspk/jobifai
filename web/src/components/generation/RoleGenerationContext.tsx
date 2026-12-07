import { Check } from 'lucide-react'
import { Link } from 'react-router-dom'
import { roleGenerationStore, type RoleFlow, type RoleGenerationState } from '../../state/roleGenerationStore'
import { Button } from '../ui/button'
import './role-generation.css'

const preferencesLink = (c: RoleFlow) => '/settings/preferences#target-role-' + encodeURIComponent(c.roleId)
const label = (c: RoleFlow) => c.kind === 'resume' ? 'Resume' : 'Cover letter'

export function RoleGenerationContext({ context }: { context: RoleFlow }) {
  return <div className="role-generation-strip">
    <div className="role-generation-strip-main">
      <h2 className="role-generation-strip-title"><span className="role-generation-dot" aria-hidden="true" />{label(context)} for {context.title}</h2>
      <p className="role-generation-note">On completion, this will be attached to {context.title} in Preferences.</p>
    </div>
    <Link to={preferencesLink(context)} className="role-generation-link">Back to Preferences</Link>
  </div>
}

export function RoleAttachmentStatus({ state }: { state: RoleGenerationState }) {
  const c = state.context
  if (!c || (!state.versionId && !state.pdfUrl)) return null
  if (state.attachment === 'attached') return <div className="role-generation-attached" role="status">
    <span className="role-generation-attached-status"><Check size={18} className="text-[var(--color-success)]" />{label(c)} attached to {c.title}</span>
    <Link to={preferencesLink(c)} className="role-generation-link">View in Preferences</Link>
  </div>
  return <div className="space-y-2 rounded-[var(--radius-md)] border border-[var(--color-border)] p-4" role="status">
    <p className="text-sm text-[var(--color-text)]">{state.attachment === 'attaching' ? 'Attaching ' + label(c).toLowerCase() + ' to ' + c.title + '…' : 'Generated, but not attached'}</p>
    <div className="flex flex-wrap items-center gap-2">
      {state.versionId && state.pdfUrl && state.attachment === 'failed' && <Button variant="secondary" onClick={() => void roleGenerationStore.retryAttachment()}>Retry attachment</Button>}
      {state.versionId && !state.pdfUrl && <Button variant="secondary" onClick={() => void roleGenerationStore.restorePreview()}>Restore preview</Button>}
      <Link to={preferencesLink(c)} className="role-generation-link">View in Preferences</Link>
      <Link to="/documents" className="role-generation-link">Saved to Documents</Link>
    </div>
  </div>
}
