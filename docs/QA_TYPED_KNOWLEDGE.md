# Private application knowledge, version 1

Phase 2 of #242 separates three identities.

| Identity | Use |
| --- | --- |
| Semantic key | Version, category and normalized requirement (concept, unit, qualifiers and threshold). No control IDs, options or requiredness. A matching key alone grants no authority. |
| Shared catalog signature | Existing sanitized wording, help, control kind and option labels. Verification, sampling and dispute handling still apply. |
| Private application and control | Owner, job, employer, platform, country, field signature, original question, options, option values, chosen answer, conditions and expiry. Current form binding and verification remain mandatory. |

New confirmations snapshot the review revision before resolution and the job title alongside the original answer. Old confirmations may omit both. The canonical answer stores selected labels (CSV for a group), with the original parallel option values kept privately. A historical row without this evidence stays as it was. Neither a display label nor an opaque value identifies a future control.

## Conservative extraction

The private projection retains the original statement. A second typed fact links to that statement by ID and confirmation revision only when the answer is canonical for its original field and the statement is either the literal answer or the unchanged question/answer template. Edits, missing context, unknown questions, help text or group qualifiers and unsupported controls can prevent extraction. Expired facts cannot render. Revocation makes the projection stale. Application-only decisions produce no reusable fact. Permissions retain their original scope and never become general facts.

Version 1 uses a small English vocabulary. It distinguishes facts, preferences, eligibility, permission, agreement, declaration, disclosure, narrative and unknown. Only explicitly supported facts and preferences become typed values. Examples include notice with a unit or lower bound, an ISO start date, weekly hours, relocation, willingness to travel at a stated percentage, city and positive work-arrangement selections. An omitted choice does not establish a negative. Numeric rendering requires an explicit matching unit. A date cannot stand in for a duration. Matching current evidence with different values requires clarification even if only one answer fits a control.

Private inference does not publish a catalog entry. The existing control renderer and job-specific checks still decide whether the current control can be filled. Full multi-select rendering and broader standing permissions belong to later phases.

## Upgrade and rollback

No schema migration or data export is needed. The private fact projection version moves from 3 to 4. A version mismatch or source change triggers the existing owner-scoped refresh on lookup. Refresh replaces derived facts and links transactionally from authoritative sources. It does not update confirmations, review history or the shared catalog. Rebuilding twice yields the same IDs and values for unchanged sources on the same day.

Use these read-only counts on the deployment database to measure adoption. A dirty row has not yet incorporated its latest changes. Counts exclude private content.

```sql
SELECT projection_version, dirty, count(*) AS owners
FROM candidate_fact_projections GROUP BY projection_version, dirty;

SELECT count(*) AS typed_confirmations, count(DISTINCT f.user_id) AS owners
FROM candidate_facts f JOIN candidate_fact_projections p ON p.user_id=f.user_id
WHERE p.dirty=0 AND p.projection_version=4
  AND json_extract(f.definition_json,'$.semantic_key') IS NOT NULL;
```

The synthetic migration test starts with a version 2 marker, one legacy literal and a second owner with no answers. Two refreshes each yield one typed notice value for the first owner and zero for the second. Revocation and refresh yield zero. No production records were queried.

For rollback deploy the Phase 2 reader (9575e4e) and matching web bundle. Its version check rebuilds the v3 index on demand. Keep the authoritative JSON and history intact. Old readers ignore the new optional fields. Avoid running both projection versions concurrently because they would repeatedly rebuild each other's index.

## Future training boundary

Phase 2 adds contracts only. There is no collection job, export, telemetry sink, grant or training run. The shareable v1 metadata schema permits structural control type, a catalog concept, prediction source, verifier state, correction source, outcome, eligibility and version numbers. It rejects arbitrary properties and free-text labels. A submitted form alone cannot mark a sample verified.

Phase 6 must keep owner, review, confirmation, revision and grant references in an access-controlled private ledger. A training grant must be independently checked against that ledger before export. Application reuse and employer permission cannot grant training rights. Treat missing or withdrawn grants as excluded. Prefer reviewed synthetic inputs. Retain real examples only while the source and grant remain valid and within the applicable retention period. The owner deletion workflow must remove private references and derived examples, invalidate affected datasets and prevent re-export on rebuild. Keep sanitized catalog review and rejection records subject to their existing ownership and deletion rules.

## Phase 3 control replay (#245)

The private v4 projection retains the public meanings of options offered alongside a confirmed set. A newly offered meaning or missing selected option requires review. The shared catalog receives the entire verified vocabulary independently of which options were selected. Browser IDs and selected values stay private. The existing training contracts and eligibility rules are unchanged.

The application input API accepts optional ordered `selections` alongside the legacy literal answer. Both must represent the same labels in current option order. A single label is literal and multiple labels use one CSV record. Native multiple selects use the checkbox contract with `input_type=select-multiple`. Deploy the server before the client. Roll back the web bundle first because older servers reject additional request properties.

For recognized independent verification groups the server returns an ordered `permission_decisions` preview. Only unqualified single-method confirmations from the same employer and country with the original explicit Yes/No statement qualify. Empty entries require a decision. The user confirms the selection for the linked jobs only. The server rechecks the preview in the confirmation transaction. Declines block selection. A bundled agreement, unknown wording or changed terms cannot inherit individual approvals.

Synthetic regression coverage includes `TestTypedConfirmationReplayAndClarification` (three months, with no exact day conversion), `TestTypedCheckboxReplay` (reordered form with replacement IDs and a comma in a label), `TestAdaptiveControl_MultipleRejectsStaleOptions` (browser mutation before fill), and `TestIndependentPermissionPreview` (two approvals, one refusal and one unresolved method). No live applications or candidate data are needed.
