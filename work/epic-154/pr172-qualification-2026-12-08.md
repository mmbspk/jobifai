# PR 172 qualification summary

This public record intentionally omits applicant job-search history, employers, listing identifiers, run identifiers and search locations. Detailed operator evidence is retained privately.

## Automated coverage

Chromium fixtures exercise uninterrupted LinkedIn and SEEK workers in both Legacy and Adaptive modes. Each controlled five-job fixture confirms four eligible submissions, defers one genuinely missing applicant fact, and continues to the final eligible job without a restart. Additional fixtures cover search criteria and pagination, listing identity, generated documents, form recovery and reuse, current-profile grounding, validation repair, persistence failures, session capture and the single-dispatch submission boundary.

The final target-preference fixture rerun passed in 54.045s after correcting a missing production answer-recorder dependency in its initial test setup. The initial combined invocation was a failure and is not recorded as a passing suite. Owned workplace metadata regression passed in 2.636s. Pinned Go 1.25.4 lint reported zero issues, and all 36 script checks passed.

## Live checks and limits

Read-only checks on the committed candidate verified current descriptions for both sites without model requests. A LinkedIn search diagnostic collected more than one page under the saved filters with zero permitted model requests and no applications. Earlier application confirmations span multiple builds and runs and do not qualify one uninterrupted batch on the final head.

The PR remains draft pending final-head CI, independent re-review, and a fresh uninterrupted live application qualification under an explicitly authorized allowance. No merge or production deployment is established by these checks.

## Review corrections

The blocking review findings are addressed by anonymizing the current public evidence, requiring independent ownership for standalone dialogs, bypassing structural recovery on known forms, preserving native prefills by default, adding account ownership and deletion to recovery storage, and distinguishing local waits from run cancellation. Migration 071 intentionally retires the unowned structural cache; application history, profiles and documents are retained.

Account-isolation and migration race checks passed (recovery 17.496s, database 31.750s, authentication 67.851s). Session diagnostics and handler regressions passed in 3.346s and 7.510s. The affected 449.543s invocation completed all four uninterrupted workers and submit-boundary cases without a reported failure, but was an overall failure because a projection fixture assumed the old unconditional structural capture. The corrected projection/known-form/optional-failure/dispatch checks passed in 23.315s. The final focused guard/prompt checks passed in 15.801s. Final pinned-toolchain lint reported zero issues.

The earlier pushed head passed full CI, including race/coverage in 42m2s. That success does not qualify these subsequent review corrections. Final-head CI and fresh live application qualification remain required. Unsupported native filter captions are scoped query failures when authentication is verified; no complete localization support is claimed. No new live applications were submitted during these fixes.

CI on 9aa4368 reported two deterministic bot-test failures: the stale-prefill fixture did not opt into the new explicit revalidation contract, and a denied document work guard fell through to Cannot Apply. The fixture now opts in; guard denial explicitly retains the job and stops before opening either platform. Cancellation, local deadline and ordinary guard rejection are covered with persisted attempts and zero skipped/applied records. The six-case focused race invocation passed in 21.022s using Go 1.25.4, and pinned lint passed. An initial sandbox-blocked test invocation was terminated and is not counted as passing.

Additional custom-widget checks passed with projection regressions in 35.358s. Unresolved required widgets hold the step; optional widgets are omitted with their native proxies, preserving unrelated known fields. Explicit accessible names retain recipient and qualifier context. The earlier proxy regression failed by filling the applicant email into a referee input; the corrected checks verify that this value stays empty in both required and optional cases. Full CI must still qualify the pushed corrected head.

## Follow-up review, 9 December

Full CI on 5c6c046 passed, including Go race/coverage in 44m33s, scripts, frontend and browser e2e. The subsequent follow-up needs its own CI qualification.

Supplemental preflight eval errors and local three-second timeouts now log a warning and preserve the existing scanned fields. Explicit authentication and capture-budget results, plus enclosing run cancellation/expiry, retain their holds. Chromium fixtures exercise an actual thrown evaluation error and a real local timeout while filling the known applicant field with no structural model requests.

The native listing resolver, legacy URL identity check and dialog ownership helpers now support a native search page with exactly one matching numeric currentJobId. A full caller-owned-page Legacy fixture registers an unmarked generic modal before filling, presses Submit once with trusted input, accepts a job-scoped confirmation marker and persists submitted_confirmed. A standalone form-scope fixture rejects missing, duplicate or wrong query IDs, foreign modal ownership, another employer and another host; form ownership alone does not grant listing identity. Existing native-press, programmatic-click, pre-existing-dialog, identity-drift and widget-proxy regressions remain passing.

The final focused race suite passed in 45.782s on Go 1.25.4. All 91 production resolver-script checks passed, and pinned lint passed. Initial follow-up invocations were failures: the test first used the wrong page-entry signature, then exposed the resolver's missing current-page search support and an assertion confusing standalone form ownership with listing identity. Only the final complete passing invocation qualifies these corrections. No new live applications were submitted during the follow-up.

## Live qualification and search follow-up

Full CI on 5085aaa passed, including Go race/coverage in 57m53s and browser e2e in 5m27s. One live Auto Bot run on its clean native build confirmed three new LinkedIn applications, with durable document references and no unresolved Submit intents. The same run continued after individual answer deferrals and restored native criteria when moving between saved locations. It was stopped for investigation; it is not recorded as a completed five-application batch.

One query exhausted its three proposal rounds: the first plan used a field outside its card, and the next two responses had invalid envelopes. The query was skipped and the run continued. The follow-up makes strict card ancestry and the exact two-key/current-snapshot envelope explicit in the prompt, and logs a bounded parser category without returned keys or values. It does not widen ownership or retry limits. These prompt improvements still need qualification on their pushed head.

The user assigned Needs Confirmation and application-question handling to a separate chat. Proposed optional-text/document-answer changes were preserved privately and removed from this branch. Confirmation-related deferrals are not claimed resolved by this search follow-up. Its focused model, JSON, search-correction and prior-review race suite passed in 59.110s on Go 1.25.4; pinned lint passed. Two successful applications remain in the current explicitly authorized live allowance. Detailed applicant/run evidence remains private.

A later read-only production-layout diagnostic found native ID-marked cards without listing anchors and two structurally identical lazy containers, only one of which owned the current listings. Version-3 methods now preserve ID presence, owned-listing, card-path and verified-forward-control facts without preserving the identifiers themselves. Anonymous Chromium fixtures cover duplicate containers, generic-button ambiguity, changed wrappers, decorative titles, conflicting markers, complete 25-card inventory and genuine historical version-2 definitions. The focused race suite and pinned Go 1.25.4 lint passed. A private real-page cold read returned all 25 observed listings, learned one method, and the immediate warm read returned the same 25 through one method hit with no model request and no application. Four successful applications have been consumed across the authorized live checks; exactly one remains for the final committed-head qualification.

The uninterrupted committed-candidate LinkedIn run continued across saved queries without a selective restart, produced the fifth confirmed application, persisted its job-specific resume version and document references, created no unresolved Submit intent, and stopped at the exact configured daily limit. During that run, two newly recovered cards exposed LinkedIn's verification caption in accessible title text while their detail pages exposed only the actual title. The strict reader correctly held those mismatches. Recovered LinkedIn titles now remove only anchored selection state and a trailing verification caption before identity comparison; interior title text and other platforms are unchanged. Cold recovery, learned warm replay with no proposal, and the resulting detail-page identity all have focused race coverage. Fresh CI is still required on the corrected head.
