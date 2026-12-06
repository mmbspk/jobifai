# Story #181 acceptance record

Per-Target-Role default resumes and cover letters, with Trial/Starter/Pro caps of 2/5/10.

## Behavior

- Preferences uses stable role identities with independent upload, saved-version selection, preview/download, replace and remove actions in the existing settings design.
- Membership limits and role updates share a SQLite write transaction. Legacy/over-cap preferences remain editable; additions are restricted. Generic saves preserve attachments and reject stale role revisions.
- Uploads retain original PDF/DOCX/text bytes without profile extraction or AI. Failed uploads/attachments do not replace an existing choice.
- Discovery persists the first originating role for LinkedIn and SEEK. AI Apply tasks can pin a role. Review allows reassignment before preparation/submission is claimed.
- The shared resolver prefers role files only under the corresponding Default policy. Missing slots retain existing behavior. Application overrides and frozen approved versions keep priority.
- Role defaults participate in retention protection. Library deletion clears live attachments and retains immutable versions used by history.

## Verification

- Race-enabled role tests cover all 12 policy combinations, independent missing slots, overrides/frozen versions, form capabilities, ownership/kind validation, upload rejection/conflicts, stale saves, concurrency, legacy limits/downgrade, unset preference defaults, reassignment and soft deletion.
- LinkedIn and SEEK tests materialize exact role resume/cover original bytes through the bot resolver and verify neither AI hook is called.
- Retention verifies a role-selected PDF survives eviction and becomes eligible after detachment.
- Frontend tests cover upload targeting, exact version selection, duplicate titles, caps, failure feedback, rename/reorder and pinning a role in AI Apply.
- Browser tests verify upload → save → refresh → rename/reorder → remove, preservation of pending blacklist edits, and a 390px layout without overflow. Local browser review checked the desktop layout and a saved two-role trial account.

Story #182 generation buttons, visible editable role instructions and automatic attachment follow #181 review/merge.
