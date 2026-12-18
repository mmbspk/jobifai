# Typed knowledge qualification record (#220)

Qualification evidence for epic #242 on the shared AI Apply and Automation Bot path. It maps each #220 requirement to automated tests, lists what is not yet proven, and gives the operator runbook, rollback and monitoring guidance. For architecture see `QA_TYPED_KNOWLEDGE.md`; for the answer pipeline see `answer-knowledge.md`.

Record the build SHA and CI run when signing off. Evidence below is automated and offline unless marked otherwise. Nothing here claims a fully initialised universal question map.

## Evidence matrix

| #220 requirement | Automated evidence | Status |
| --- | --- | --- |
| Upgrade fixture: legacy `mapping_UUID`, confirmed permissions, empty catalog, dirty or absent projection, no mandatory Profile save | `TestApplicationAnswersMigrationPreservesFactsMappingsAndAttempts`, `TestConfirmedMeaningMigrationKeepsLegacyConfirmationNarrow`, `TestOriginalAnswerFieldMigrationPreservesExistingRecords`, `TestQuestionTrainingMigrationRollsBackWithoutChangingCatalog`, projection v3 to v4 refresh test (see `QA_TYPED_KNOWLEDGE.md`) | Covered. `TestPreEpicDatabaseUpgradesWithoutAProfileSave` downgrades to migration 80, seeds all legacy shapes at once, upgrades, answers without a Profile save and checks rollback. |
| Corpus: education, work rights, compound sponsorship, salary, dates, availability, relocation, durations, permissions | `TestCompoundSponsorshipIsAnsweredFromSavedAnswersWithoutAModel`, `TestApplicationAnswerSponsorshipTimingAndScopedEvidence`, `TestCurrentProfileFacts_*Salary*`, `TestProfileBinding_NullableRelocationAndSponsorshipStayIndependent`, `TestDateControlsAreFilledInTheirExactFormat`, `internal/eval/questiontraining` semantic-family fixtures, `TestQuestionCorpusMeasuresProviderCalls` | Covered for the locally readable wordings: 12 cases, 8 answered from owned facts with zero model calls, 4 unseen or unsafe wordings send exactly one model call each. Education, work rights, salary and relocation corpora rely on the tests listed. |
| Negative: unknown, contradictory or expired facts, changed consent, pay qualifiers, unsupported controls, hostile text; never infer No or consent | `TestBuildApplicationQuestionsPrompt_SponsorshipMissingIsNotNo`, `TestDottedSalaryBandsAreNeverAnsweredFromFacts`, `TestCVEvidence_ContradictionInUnquotedTextPreventsHydration`, `TestCurrentProfileFacts_CachedWorkRightsExpireAtSiblingVisaDate`, `TestJobPageModelHostileTextCannotGrantActions`, `TestApplicationAnswerUnplannedControlCannotCallLegacyProvider` | Covered |
| Both entry points: durable wait, answer, resume, dedupe, tab ownership, backpressure, timeout and deferred retry, restart | `internal/applicationinput` coordinator suite, `TestHeldApplicationResumesOnItsOwnTab`, `TestStopAndRestartTurnLiveWaitsIntoDeferrals`, `TestDeferredRequestResolvedElsewhereIsReadyToRetry`, `TestApplicationInputHTTP_DeferredLaterSkipRetryAndCannotApply` | Covered offline. Browser reconnect against a live site is not tested. |
| Review enabled and disabled preserve submission settings, freshness, quotas, duplicate protection | Existing bot submission and review suites, run in full CI with `-race` | Covered by existing suites; no new dedicated test. |
| Review UI edits long dropdowns, diagnoses missing permission versus capture issue | `web/e2e/application-input.spec.ts`, `FormMappingReview.test.tsx`, `OriginalAnswerControl.test.tsx` | Covered offline |
| Dates: native min, max and step, stated formats, split boxes, picker reformat, ISO rejection | `TestBindingConditions_NativeNumberBoundsAndStep`, `TestCaptureDateFormatReadsOnlyExplicitRepresentations`, `TestDateFillMustSurviveThePickerSettling`, `TestDateFormatRejectsISOValuesFromOtherPaths`, `TestDatePartListsMustOfferEveryExpectedValue` | Covered offline |
| Desktop and mobile keyboard and dark-mode flows | `web/e2e/application-input.spec.ts` (desktop, 320px mobile, mobile keyboard, dark-mode keyboard), `workspace-design.spec.ts`, `navigation.spec.ts` | Covered offline for the header, panel, Jobs menu and Dashboard AI Apply banner. Since #240, AI Apply opens the shared panel. The dark-mode keyboard fixture answers a running task once, closes the panel and checks that the task resumes. |
| #228 LinkedIn duplicate and unchanged-Review sequence | `TestLinkedInNativeAgreementCheckboxes_*`, `TestAdaptiveLinkedInQuestionStep_TrustedReviewTransition`, `TestNativeNavigation_ReviewSubmitSignalWithoutProgress` | Replayed the sanitized fixtures from merged #229. Empty labels and sibling validation hid two required agreements. A changing internal job ID also prevented reuse on retry. The tests check separate decisions, same-listing aliases, rejection of unrelated listings, and Review without clicking Submit. See [#228](https://github.com/mmbspk/jobifai/issues/228) for historical live evidence. |
| Exact-head Go race, frontend and E2E | CI on the PR head | Passing on `90a33d1` (run 50234535032). Re-check on the final head. |
| Live LinkedIn or SEEK testing | None | Optional, needs explicit authorisation, must stop before submission. |

## Follow-up checks on the #251 branch

The local seed 42 replay with report schema v3 verified cross-user isolation through the catalog and private fact projection. The classifier made one unsafe permission prediction in eight validation cases and none in eight held-out cases. The validation prediction previously counted only as an unsupported claim. Both it and the accuracy regression block promotion. No provider was called. Repeated prompts and provider cost are unmeasured.

| Check | Local evidence |
| --- | --- |
| Country and worldwide permissions | `TestWorldwidePermissionRoundTripAndNarrowing` exercised the live queue API and Settings. `TestWorldwideOptInAndReviewedPrivacyWording` checked changed text, missing text and restricted methods. |
| Training authorization | `TestTrainingConsentHTTP` checked separate opt-in, admin review, self-approval denial, withdrawal before and after review, rejection, source deletion and snapshot invalidation. `TestTrainingConsentRollbackPreservesExternalGrants` checked rollback. |
| User interface | 597 frontend tests passed. All five application input Playwright cases passed on desktop, mobile and keyboard paths including dark mode. |
| Provider-call corpus | 12 synthetic cases produced eight answers from owned facts and four calls to the stub for unknown or unsafe cases. In `TestQuestionCorpusCatalogProviderCalls`, both sponsorship and salary needed one stub call per question with an empty catalog and one with only one independent reading. With sampling off, verified and reordered choices needed none. Production sampling remains enabled. |

This local evidence supplements the CI record above. Run the release checks again on the final pushed commit.

## Remaining release checks

Record final CI against the pushed revision. No fresh live-site attempt was made for this qualification. Offline fixtures do not establish selector stability on a changed site.

## Operator runbook

Three separate mechanisms exist; do not diagnose one as another.

| Symptom | Mechanism | Check |
| --- | --- | --- |
| A question is asked that the profile already answers | Available facts. The projection rebuilds on lookup without a Profile save. | Compare `candidate_fact_projections.dirty` and `projection_version` with `QA_TYPED_KNOWLEDGE.md`. Check the fact has the right scope, unit and expiry. |
| The same wording is asked of many users | Catalog learning. A meaning needs verified readings before it answers. | Look at admin eligibility counts. A missing meaning is a coverage limit, not a fault. |
| Gaps are released late or labelled "background" | Background answering, with its own credit limit. | Usage page label and the existing limits. |

Safe retry: a timed-out or deferred request is retried only through the existing deferred path, never in the same run. Use Later or Skip in the application input panel. Never edit the database to answer a request. The three-minute timeout, three pending applications and pause/stop behaviour are unchanged.

## Rollback

- The Phase 7 tooling is offline and affects no live path; stop running it to roll it back. Run `question-training purge` to remove exports in a directory. Copies made elsewhere cannot be revoked.
- Migration 081 rolls back without touching the catalog (`TestQuestionTrainingMigrationRollsBackWithoutChangingCatalog`). Training grants are separate and withdrawable.
- To return to the Phase 2 reader deploy `9575e4e` and its web bundle. Facts, confirmations, requests and application history are preserved. Do not run two projection versions at once.
- Follow existing admin rollout conventions for activation. Structural observations are collected privately. Export of real metadata requires a separate grant and independent review. For migration 082 rollback, revoke in-app grants by rolling down to 081 and purge exported copies as described in [the rollback guide](../QA_TYPED_KNOWLEDGE.md).

## Monitoring

Watch after rollout:

- Free-answer share after ARIA gating.
- Requests for information the user already supplied.
- Waits, timeouts and deferrals.
- Provider cost and background-answering usage.
- Wrong reuse reports and disputes.

Sampling stays enabled by default. Zero is an explicit admin choice, and the existing server-log audit of sampling changes is retained.

## Suggested user smoke checklist

Run on a test account with a synthetic profile. Stop before submission.

- A date is retained without swapping day and month.
- A salary band covers the range exactly; decline is never selected.
- Short factual editor text is retained.
- No question is repeated for an existing scoped answer.
- A pending prompt resumes the same job.
- An optional list is nonblocking.
- Usage labels background answering separately.
