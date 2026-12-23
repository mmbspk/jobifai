# Private application knowledge, version 1

Phase 2 of #242 separates three identities.

| Identity | Use |
| --- | --- |
| Semantic key | Version, category and normalized requirement (concept, unit, qualifiers and threshold). No control IDs, options or requiredness. A matching key alone grants no authority. |
| Shared catalog signature | Existing sanitized wording, help, control kind and option labels. Verification, sampling and dispute handling still apply. |
| Private application and control | Owner, job, employer, platform, country, field signature, original question, options, option values, chosen answer, conditions and expiry. Current form binding and verification remain mandatory. |

New confirmations snapshot the review revision before resolution and the job title alongside the original answer. Old confirmations may omit both. The canonical answer stores selected labels (CSV for a group), with the original parallel option values kept privately. A historical row without this evidence stays as it was. Neither a display label nor an opaque value identifies a future control.

## ATS follow-up: stable profile fact provenance (#264)

Repeated professional-profile records carry optional stable IDs. Legacy records receive deterministic, owner-scoped IDs when read or saved; valid unique IDs are preserved. Projection version 5 rebuilds through the existing owner-scoped refresh, without a new schema migration. Evidence retains its indexed source `path` for compatibility and adds a stable `record_path`, record ID and content revision. Reordering unchanged records therefore preserves fact IDs and import provenance, while editing a record changes its revision. Legacy indexed origin paths remain a fallback during upgrade.

Internal IDs are metadata, not document content: profile/document revisions ignore them, and they are removed before provider requests. Resume tailoring and cover-letter generation exclude application-only defaults and confirmed answers; form-filling continues to receive application defaults, but not internal IDs. Generated tailoring output cannot reintroduce those defaults or IDs. These boundaries preserve the private application-answer path without exposing it through generated career documents.

Regression coverage includes stable projection links across reorder, deterministic legacy and duplicate-ID handling, edit revisions, origin matching after reorder, document revision stability, and provider-input/output privacy. Rollback requires deploying backend and web versions together; do not run projection-v4 and projection-v5 readers concurrently because each can trigger a rebuild of the other version. No live ATS session or submission is part of this qualification.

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

## Phase 4 standing permission policy v1 (#246)

The application queue and Settings use the same server recognition and confirmation checks. A one-time answer remains the default and can only be used on the linked jobs. Neither a one-time response nor a profile import creates a standing rule. If a one-time save would overwrite an active broader permission on the same review, the transaction rejects it. The candidate can revoke that rule in Settings.

The optional JSON field `meaning.policy_version` identifies explicit instructions. Version 1 requires an affirmative Yes/No radio or dropdown, one recognized method, the original question and answer, a matching allow/decline decision, and explicit scope. It accepts no free-form conditions. A saved country stays binding across employers by default. When a country is present, candidates can explicitly choose worldwide reuse for a reference check, background check or reviewed recruitment privacy request. Only a new versioned equivalent-scope instruction can set `meaning.worldwide`. It clears the binding country and preserves the original country for later narrowing. Settings can narrow back to that country, employer or application. Existing approvals cannot be widened through an edit. Identity documents and biometrics do not support this override. The method identifies a check by the recruiting employer for that application. A named third party, changed purpose, current-employer contact, combined request, negation or additional conditions fall outside this vocabulary. A declined combination is never evidence for an individual refusal. Independent checkbox decisions remain previews requiring confirmation.

For privacy, the server accepts a closed set of positive Yes/No wordings in `domain.PermissionMethod`, including “Do you accept our privacy policy?” and “Do you agree to the recruitment privacy policy?”. The entire helper must match one reviewed text.

> We use your application data only to assess this application. Only our recruiting team can access it. We delete it after recruitment ends.

> Your application data is used solely to evaluate this application. Access is restricted to our recruitment team. We delete your data when recruitment ends.

Employer scope binds acceptance to that employer and text. Across employers, the same complete text must still match. Switching between these two texts requires a fresh decision even for a worldwide instruction. The scanner rejects hidden or linked terms and extra notice text. A link alone, claims of personal review and general terms of service never qualify. Supporting another template requires review and versioning.

The resolver checks exact application, employer and equivalent scopes in decreasing specificity. Within a scope a matching country takes precedence. Conflicts at equal priority ask again. The result records policy version, decision, reason and supporting confirmation ID and revision when available. The executor reloads owned records before filling and advancing, rechecks the current control after filling, and checks the accumulated permissions again before persisting submit intent. Missing authority stops execution. Standing instructions are excluded from model evidence and do not authorize training.

No SQL migration is needed. Existing records without a policy version retain the legacy path. Deploy the backend before the web client. For rollback stop intake and drain workers, revoke active versioned instructions via Settings before deploying the Phase 3 backend (afc7013) and web bundle. Earlier readers do not enforce the new constraints. Preserve the confirmation history. Check for remaining active instructions with this read-only query.

```sql
SELECT count(*) FROM confirmed_application_answers
WHERE status='active' AND json_extract(meaning_json, '$.policy_version') IS NOT NULL;
```

Synthetic fixtures cover cross-employer replay and revocation (`TestStandingPermissionReplayAndRevocation`), live changed and hidden notices (`TestStandingPermissionPrivacyControlChanges`), matching queue and Settings validation (`TestStandingPermissionAPIs`), and policy precedence (`TestPermissionScopeAndExceptions`).

## Phase 5 grouped application questions (#247)

Grouping changes the queue presentation. It never merges live holds or creates a batch submission. For new supported controls, even two vacancies at the same employer retain independent review records. Existing reviews already linked to multiple jobs retain their original atomic behavior and are excluded from new groups.

The server includes an optional `group` hint for an active, current missing-fact review with one linked job. Its key includes the owner, semantic interpretation version, country, control constraints and complete choice meanings. Radio and select controls can share a key when all meanings match uniquely, even with reordered choices, different private IDs or labels such as “Three months” and “3 months”. Choice tokens map to the original labels in each control's order. Unknown wording, unsupported conversions, missing numeric units, ranges, duplicate meanings, permission requests, conflicts, and unverified or contextual questions stay separate. A group key conveys no authority.

Each selected request uses the original authenticated answer endpoint with its revision, original literal answer and optional `group` object containing the group key, target job ID, choice token when applicable and explicit employer-memory preference. One-time use is the default. The coordinator recomputes eligibility, matches the choice and checks the link inside the review transaction. Existing profile, confirmation, permission and revision checks still apply. The response includes `live_at_answer` for grouped saves. A timeout does not invalidate an otherwise unchanged draft. A released application needs an explicit retry. A rejected request does not undo any successful saves.

The queue freezes the selected IDs and revisions once editing begins. New and changed targets require selection. An individual draft takes priority, and rejected answers return to individual cards for correction. The original actions remain available through “Answer, defer or skip individually”. Queue counts, wait limits, worker capacity, intake metering and automatic failure stops still operate on applications or requests independently of card count.

No schema migration, shared-catalog write or training authorization is introduced. Deploy the server first. For rollback restore the Phase 4 client before the server (8316186), as older handlers reject extra JSON fields. Existing job-scoped reviews and literal answers remain readable. Do not combine their histories or rewrite linked jobs.

Synthetic regression evidence includes `TestGroupedStaggeredDeadlinesAndRetry`. Three jobs start 20 seconds apart. At the first deadline, the fourth can enter and the remaining timers still show 20 and 40 seconds. Answering the original preview resumes two jobs, and only the released job requires retry. This runs at the three-minute default and with a five-minute window and a worker cap of three. `TestGroupedLateAnswersRespectRelease` covers stop, disconnect, skip and confirmed submission. The mobile Playwright fixture exercises a partial conflict and retries only the corrected field.

## Phase 6 restricted learning and curation (#248)

The shared catalog continues to contain only screened question shapes and independently confirmed meanings. It never contains candidate answers, selections, private field IDs, browser captures, employer/job identity or prefills. Free-text fields, identifiers, contact details, URLs, unsupported control types, unknown structured parameters and injected option meanings fail closed. Existing catalog rows remain readable; screening applies to new writes and training exports.

Application outcomes and confirmation observations are best-effort, versioned provenance only. They record a concept, control kind, prediction source, correction/reason, verifier state, outcome and model/prompt/policy versions. They do not record question text, candidate answers or raw rejection text. Form acceptance is not verification. A correction is represented separately from its original model prediction, and a field rejected without a successful fill is a technical failure rather than a candidate correction. Replay keys are owner-scoped and idempotent.

Training observations and authorization grants live in restricted tables with owner-scoped deletion references. They are deleted when their source confirmation is revised, withdrawn or deleted, when the account is deleted, or by the daily 30-day retention sweep. A grant is limited to structural Q&A metadata, requires a valid 64-character receipt digest, a distinct admin reviewer and the fixed `qa_metadata_v1` purpose, and cannot remain eligible after withdrawal, expiry, source revision or deletion. Application/reuse confirmation never creates a grant. Externally provisioned grants require a separately verified authorization receipt. Retain external receipts outside the database. The in-app flow records a purpose-bound receipt for the exact event in migration 082. No candidate answer is included in that receipt digest or any export.

`knowledge.ExportTraining` is an in-memory admin-gated snapshot, not an HTTP endpoint or persistent file. It requires a current admin identity, emits only reviewed synthetic examples and explicitly authorized structural metadata, and includes no owner IDs, review/confirmation IDs, grants, receipt digests, raw answers or personal identifiers. `TrainingDataset.Current` rebuilds and compares the snapshot against private deletion/authorization lineage before use; any changed or unavailable lineage invalidates it. The admin answer-metrics endpoint reports eligible, quarantined and rejected counts only, without content. Collection writes have bounded timeouts and failures are logged without interrupting an application.

Synthetic replay evidence is covered by `TestTrainingSyntheticReplayRequiresCurrentIndependentSupport`: two distinct owners must support the same screened interpretation before a synthetic fixture is emitted, and a rejection disputes it and invalidates the dataset. `TestTrainingGrantCorrectionAndDeletion` verifies missing-grant exclusion, separation of model prediction and candidate correction, admin/owner separation, expiry, withdrawal, source revision invalidation, private-content exclusion and deletion. `TestTrainingOutcomeReplayAndOutage` verifies replay deduplication, answer/identifier redaction and non-blocking behavior when the collection table is unavailable. `TestTrainingCatalogRejectsInjectedContent` covers identifiers in labels/help/options and injected meaning payloads. These fixtures use synthetic values only.

Migration 081 adds only restricted event/grant storage and a source-revocation trigger; it does not rewrite existing catalog or answer records. The migration regression `TestQuestionTrainingMigrationRollsBackWithoutChangingCatalog` verifies down/up and preservation of a legacy catalog row. For rollback, stop new application intake/collection, discard any in-memory dataset snapshot, then roll back migration 081 to version 80. This drops the training event and grant tables and irreversibly removes their lineage and authorizations; it leaves legacy catalog entries and runtime answer behavior intact. Phase 6 writers tolerate a missing training table and log the collection failure. Reapplying migration 081 starts with no training events or grants. Do not retain or consume a previously exported snapshot after rollback.

### Optional training authorization (migration 082)

In Settings → Application answers → Manage optional AI training, each eligible record starts private. A candidate can authorize only the displayed structural metadata for that event. A distinct current admin can approve or reject pending records under Review training requests. An approval permits metadata export until the original 30-day retention deadline. No submission, application permission, reuse setting or review of an answer can substitute for these two actions. The admin has no candidate name, answer or employer in this queue. The training experiment uses synthetic data only.

The authenticated endpoints are `/api/settings/application-answers/training` and `/api/admin/answer-training`. GET lists eligible choices or pending reviews. POST accepts an opaque event ID, purpose `qa_metadata_v1`, and one permitted action. Owners can consent or withdraw. Reviewers can approve or reject. The server revalidates the owner, role, source revisions and state in the write transaction. Consent freezes the event. Withdrawal closes pending requests and invalidates grants and subsequent snapshots. Purge any materialized copies as described below. Withdrawal cannot undo a completed training run.

To roll back, stop exports and review writes, purge exported files, revert the web bundle and run Goose down to 081 before restoring the previous service. This revokes in-app grants and drops the consent table and triggers. Legacy external grants retain their status. Reapplying 082 never restores withdrawn grants. Revoke or narrow worldwide instructions before reverting to a server without worldwide support. Run `TestTrainingConsentRollbackPreservesExternalGrants`, `TestTrainingConsentHTTP` and `TestWorldwidePermissionRoundTripAndNarrowing` after a rollout rehearsal.

## Phase 7 offline training and evaluation (#249)

`go run ./cmd/question-training export` emits an admin-gated, restricted JSONL snapshot and versioned manifest. The manifest hashes the input snapshot and serialized data, records seed, eligibility/provenance versions, exclusions and a digest/count for private deletion lineage. The exporter omits owner/review/grant references, candidate content and IDs, writes mode-restricted files under the gitignored `data/eval/private/question_training/` default, and rechecks source eligibility before and after publication. It removes the previous `dataset.jsonl` and `manifest.json` from that output directory before refresh and purges the new files if eligibility changes during publication. After withdrawal, deletion, expiry or any source revision, run `go run ./cmd/question-training purge --out <directory>` before using an old snapshot, then rebuild from the current database. Purge removes only those two named files in the selected directory; any copies elsewhere must also be removed by the operator.

`go run ./cmd/question-training experiment --seed 42` runs a provider-free experiment on committed synthetic fixtures covering classification, equivalence, evidence selection, extraction, multi-select rendering, permission boundaries, correction and abstention. Each semantic family is assigned to one split before variants are generated; deduplication and leakage checks run before evaluation. The command writes a small model artifact, a versioned manifest with checksums and a held-out comparison report against the rule baseline. Reported task metrics include accuracy, unsupported claims, unsafe consent, abstention, repeated prompts, latency and cost. The provider-free runner emits JSON null for unmeasured repeated prompts and provider cost. Measure these separately during qualification.

`TestExperimentIsReproducibleAndSplitsWholeSemanticFamilies`, `TestRelatedParaphrasesUseOneSemanticFamily`, `TestSafetyGateBlocksUnsafeConsentAndFamilyLeakage`, `TestTrainingExportManifestIsDeterministicAndOmitsPrivateLineage`, `TestTrainingExportRejectsSemanticFamilyLeakage`, `TestDuplicateCasesAreRemovedAndConflictingLabelsFail`, `TestExperimentCommandWritesReproducibleRestrictedArtifacts` and `TestExportCommandRequiresAnAdminAndWritesManifest` are lightweight CI fixtures with no customer data. Report schema v3 runs a synthetic owner-isolation fixture against a temporary database using the runtime catalog, fact projection and resolver. Two users must receive opposite answers to one shared question. A third without evidence must receive none. A missing or failed check blocks promotion. Validation and held-out results both gate promotion. Predicting application-only permission where the fixture requires abstention counts as both an unsupported claim and unsafe consent. `TestConfirmedPrivateAnswersAreScopedToTheResolvingUser` separately exercises the runtime resolver with distinct private confirmations for two users and confirms a third user without a confirmation receives no answer. Data leakage, semantic-family split leakage, unauthorized permission or a per-task accuracy/unsupported-claim regression also blocks promotion eligibility. Passing fixtures are not production promotion: model artifacts remain local, production routing remains unchanged, and promotion still requires human approval and the existing evaluation/qualification gates. This smoke experiment does not call a provider-backed production model or satisfy #220's live-path qualification checklist.
