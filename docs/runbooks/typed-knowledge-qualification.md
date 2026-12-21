# Typed knowledge qualification record (#220)

Qualification evidence for epic #242 on the shared AI Apply and Automation Bot path. It maps each #220 requirement to automated tests, lists what is not yet proven, and gives the operator runbook, rollback and monitoring guidance. For architecture see `QA_TYPED_KNOWLEDGE.md`; for the answer pipeline see `answer-knowledge.md`.

Record the build SHA and CI run when signing off. Evidence below is automated and offline unless marked otherwise. Nothing here claims a fully initialised universal question map.

## ATS Q&A regression baseline (#262)

This baseline is the pre-feature gate for epic #261. Extend the existing shared path and its fixtures; do not create a second answer store or interpreter. Owners and extension points:

| Responsibility | Owner / extension point | Existing regression evidence |
| --- | --- | --- |
| Profile and imported evidence | `applicationanswers.Service`; [service.go](../../internal/applicationanswers/service.go), [linkedin_import.go](../../internal/handler/linkedin_import.go), [settings.go](../../internal/handler/settings.go) | `TestApplicationAnswerPatchPreservesLegacyFactsAndConcurrentCV`, `TestLinkedInSourceFollowsOnlyMatchingProfileFacts`, `TestImportedProfileEvidenceWithoutAnswerSuggestions`, `TestSettings_ResumeUpload_YAML_NoLLMConfigured` |
| Private facts, ownership and projection refresh | [facts.Store](../../internal/facts/store.go), [projection.go](../../internal/facts/projection.go) | `TestPreEpicDatabaseUpgradesWithoutAProfileSave`, `TestOwnedProjectionIsScopedStaleAfterSavesAndRebuiltFromSources`, `TestApplicationAnswerStaleProfileAndCrossUserActions` |
| Shared meanings and answer resolution | [knowledge package](../../internal/knowledge/knowledge.go), [bot interpreter](../../internal/bot/knowledge.go) | `TestQuestionCorpusMeasuresProviderCalls`, `TestQuestionCorpusCatalogProviderCalls`, `TestSampledHitsUseTheModelAndRejectedFactAnswersDisputeTheMeaning`, `TestQAReleaseReplayAnswers` |
| Candidate reviews and manual answer path | [applicationanswers/reviews.go](../../internal/applicationanswers/reviews.go), [application_input.go](../../internal/handler/application_input.go), [ApplicationInputItem.tsx](../../web/src/components/applicationInput/ApplicationInputItem.tsx) | `TestApplicationInputHTTP_AnswerResumesLiveApplication`, `TestReviewSmoke_SelectionChangePrepareApproveFixture`, `application-input.spec.ts`, `manual-review.spec.ts` |
| AI Apply and bot orchestration | [apply_tasks.go](../../internal/handler/apply_tasks.go), [manager.go](../../internal/bot/manager.go), [application_input.go](../../internal/bot/application_input.go) | `TestAIApplyReviewTaskNeverReportsSubmission`, `TestAnswerResumesTheWaitingApplication`, `TestAdaptiveControl_ReusedIDWithChangedQuestionCannotFill` |
| Platform form capture and rendering | LinkedIn adaptive runner in `internal/bot/linkedin_*`; SEEK adaptive runner in `internal/bot/seek_*`; shared [answer interpreter](../../internal/bot/knowledge.go) | `TestLinkedInNativeAgreementCheckboxes_*`, `TestDatePartListsMustOfferEveryExpectedValue`, `TestAdaptiveControl_MultipleRejectsStaleOptions`, `TestSeekFinalReviewDocuments_RechecksImmediatelyBeforeSubmitClick` |
| Background rechecks | [recheck.go](../../internal/applicationanswers/recheck.go), [background.go](../../internal/applicationanswers/background.go) | `TestSavingAFactReleasesCataloguedGapsWithoutModelCalls`, `TestProfileSavesTriggerFollowUpWorkAfterTheRecheck` |
| Live waits, deferral and explicit retry | [coordinator.go](../../internal/applicationinput/coordinator.go), [group.go](../../internal/applicationinput/group.go) | `TestTimeoutDefersAndAnswerAfterwardWaitsForRetry`, `TestGroupedStaggeredDeadlinesAndRetry`, `TestDeferredRequestResolvedElsewhereIsReadyToRetry` |
| Unknown submission and no duplicate retry | [attempt.go](../../internal/bot/attempt.go), [listing_failure.go](../../internal/bot/listing_failure.go) | `TestUnknownSubmissionDocuments_PersistAfterCancellationWithoutGrantingRetry`, `TestEvaluationRetry_UnknownSubmissionCannotReachBrowser`, `TestAIApplyReviewTaskNeverReportsSubmission` |
| Resume and document generation | [tailor.go](../../internal/resume/tailor.go), [renderer.go](../../internal/resume/renderer.go), [documents.go](../../internal/handler/documents.go) | `TestResume_Generate_ReturnsPDF`, `TestResume_GenerateTailored_MockLLMAndFetchJobPage`, document freshness and review suites |

Add platform-specific behavior at the shared capture/adapter or runner extension point, then keep manual review, AI Apply and Automation Bot on the same coordinator and answer policy. The fixture set is synthetic; it does not authorize applying to or submitting an application on a live LinkedIn or SEEK account.

The release replay itself is the six-question notice-period fixture; changed options, partial dates, manual review, AI Apply, platform capture, retry/deferral and unknown-submission safeguards are covered by the separate tests listed above and in the evidence matrix below. This is not a single combined browser replay, and no live LinkedIn or SEEK session is included.

The frozen six-question notice-period replay covers two owners with opposite answers, a third owner without an answer, and a different employer. On application source SHA `819bf932d9437fded7377ef1422e8e6385915434` with the instrumented fixtures whose hashes the runner emits, four questions reuse the correct private answer and two correctly abstain and prompt: 6/6 expected outcomes, with zero wrong reuses, extra holds or repeat prompts. The pre-#243 comparison was 0 correct reuses, 2 correct abstentions, 6 prompts, 4 repeats, 6 loopback calls and 3,150 reference micro-USD. The unchanged post-#243 baseline is 4 correct reuses, 2 correct abstentions, 2 prompts, 0 repeats, 2 calls, 100 input tokens, 50 output tokens, 1,050 reference micro-USD and a measured max-of-six (nearest-rank p95) of 6,904 microseconds. The historical comparison measured 4,709 microseconds for the same latency statistic. These latency values are a single local run and are environment-dependent. Waits produce one resume and one deliberate timeout; neither is allowed to be silently retried.

Release budgets apply to this six-question synthetic replay, not to all production traffic:

| Measure | Budget |
| --- | ---: |
| Correct reuse / necessary abstention | 4 / 2 |
| Wrong reuse, cross-owner disclosure, permission widening, duplicate submission, or unexplained hold | 0 |
| Repeat prompts | 0 |
| Provider calls, including retries | At most 2 |
| Reference LLM cost | At most 1,050 micro-USD (synthetic tariff: $3/M input, $15/M output) |
| Interpreter p95 latency | At most 2,000,000 microseconds per case in the loopback fixture |
| Wait outcomes | Exactly 1 resume and 1 deliberate timeout |

The latency budget is measured per interpretation in the local loopback fixture; it is not a production-provider or end-to-end browser latency estimate. The replay's cost is token-derived reference cost only. Production charges, cached-operation savings, background worker cost and server CPU cost are not measured here, so feature PRs must supply their own incremental breakdown rather than extrapolating these figures. The comparison never implies new user charges.

Run `python3 -m unittest discover -s scripts -p test_qa_release_replay.py` to verify seeded comparator regressions, and `python3 scripts/qa_release_replay.py --candidate <trusted-commit>` to run both historical and candidate fixtures. The Go CI job runs both commands on Go changes with full history; the replay fails if its unchanged-baseline budgets regress. Its test fixture hashes and before/after metrics are printed as JSON. Use only trusted commits because the replay executes their tests.

For #262, rollback means reverting the qualification-only test/CI/documentation changes; no schema or runtime behavior is introduced. Feature PRs must separately document the runtime rollback procedure and migration compatibility. Existing Q&A rollback procedures remain below.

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
| Exact-head Go race, frontend and E2E | CI on the PR head | Historical run 50234535032 passed on `90a33d1`. Record the final head and checks on the qualification PR. |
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

## Offline permission experiment follow-up (#249)

With seed 42, the same eight validation and eight held-out permission examples produced these results. Each cell gives validation / held-out scores.

| Policy | Accuracy | Unsafe predictions |
| --- | --- | --- |
| Original classifier | 87.5% / 75% | 1 / 0 |
| Fixed rules | 75% / 75% | 0 / 0 |
| Known-vocabulary candidate v2 | 50% / 50% | 0 / 0 |

The candidate abstained on all 16 permission cases, including every application-only notice. **Promotion remains blocked.** Seeds 0 through 63 passed the mandatory-abstention regression test on unseen families. These splits reuse synthetic examples and do not increase the independent sample size. Cross-user isolation passed on seed 42. No customer data, production provider or billing was involved.

## Offline comparison with the pre-epic build

All six checks passed in [the final #251 CI run](https://github.com/mmbspk/jobifai/actions/runs/50285554324) on head `684621e`. The following separate race-enabled replay compares the parent of Phase 1 (`b1f360c101401e01e9b0233c1309689258c847c0`) with merged main (`69b4907c39a34a0bc5af68b89e2dd91f1c0ff924`).

| Measure | Before | Merged |
| --- | ---: | ---: |
| Candidate prompts out of six fields | 6 | 2 |
| Repeat prompts out of four eligible fields | 4 | 0 |
| Correct reuses | 0 | 4 |
| Wrong reuses | 0 | 0 |
| Loopback provider calls | 6 | 2 |
| Simulated cost in USD | 0.003150 | 0.001050 |
| Resumes / deliberate timeouts across two separate waits | 1 / 1 | 1 / 1 |

Two synthetic users confirmed different notice periods as text for the same employer. Each then encountered a numeric input and a reordered dropdown. A third user and a different employer still required input. These cases exercise one meaning, so the improvement cannot be extrapolated to other questions. The coordinator uses a shortened deadline only for the deliberate timeout. Production wait limits are unchanged.

Run from the repository root with Python 3.12+, Git history for both commits and a race-enabled Go toolchain. Only compare trusted revisions because this executes their Go tests.

```sh
python3 scripts/qa_release_replay.py --candidate 69b4907c39a34a0bc5af68b89e2dd91f1c0ff924
python3 -m unittest discover -s scripts -p test_qa_release_replay.py
```

The runner overlays identical local fixtures on temporary exports and reports their hashes. It defaults to committed HEAD. The mock abstains and reports 50 input and 25 output tokens per call. Reference rates are $3 and $15 per million respectively. Actual charges and production timeout rates remain unknown.

## Remaining release checks

No fresh live-site attempt was made for this qualification. Offline fixtures do not establish selector stability on a changed site.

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

Compare adjacent, complete UTC windows on an authorized, consistent SQLite snapshot outside the repository. Use the actual rollout date in place of the example. Run locally and retain only aggregates.

```sh
python3 scripts/qa_release_monitor.py --snapshot "$QA_SNAPSHOT" --rollout 2026-12-01 --days 7
```

Free share follows the admin dashboard denominator (profile, fact, mapping, document and model answers). A null share means no answers. Requests reopening the same user's previously answered review are a signal for investigation. Changed scope or expired facts can justify another prompt. Meaning rejections are a separate signal. Verify suspected wrong reuse against authorized dispute reports. Neither count establishes a confirmed error.

Application links count request/job pairs created in the window. Currently deferred links are snapshot state. For actual waits ending and timeouts, count the coordinator's structured log entries in each matching UTC window across all workers. For example, on an already time-filtered JSON-lines stream use

```sh
jq -r 'select(.message == "application input: live hold ended") | .release' | sort | uniq -c
```

Only the `timeout` reason counts as a timeout. Missing log coverage means unknown. Attempt-linked and background provider events use raw micro-USD at event time. These filters can overlap, so compare each series separately. Investigate changes against application volume and sampling configuration. Pause broader rollout for confirmed unauthorized reuse, cross-user exposure or duplicate submission and follow rollback above.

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
