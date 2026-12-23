# ATS benchmarks (#273)

`internal/benchmark` is an offline, deterministic harness. It makes no provider call, opens no browser and submits nothing, so it runs in CI as part of `go test ./...`.

## What it scores, by profession cohort

- **Fact preservation** — profile facts that survive DOCX export unchanged.
- **Unsupported claims** — an invented metric and credential must be blocked; the faithful profile must not be (false block rate).
- **Requirement recall / false skips** — supported job requirements, including ones found only in an older role, must remain in the scoring evidence.
- **Local compute** — p95 microseconds per case, and provider calls (must be zero).

Cohorts: healthcare, finance, trades, education, administration, research, creative, technical. Each has a standard, a career-break and a sparse variant across several markets and languages. All data is synthetic; no production profile, answer or posting is used.

## Splits

A whole family (cohort) is assigned to dev or holdout by hash, so related cases never straddle the split. Tune against dev only; the holdout is for final checks.

## Budgets and regressions

`releaseBudgets` in `benchmark_test.go` is enforced on both splits. A failing fixture proves a violation names its cohort, and `Report.Regressions` lists per-cohort drops against a baseline, worst first. Reports include sample sizes.

## Evidence tiers

`offline_extraction` is measured here. `mock_form_replay` is the Q&A regression replay (`scripts/qa_release_replay.py`). `vendor_sandbox` is recorded as `unverified`. Abstention, repeated questions and permission safety are reported as not measured here and covered by the replay; cost per successful application needs production baselines that do not exist yet.

## Development baseline

`baseline_test.go` records the development split before #268 generation changes: all five dev cohorts score 1.0 on fact preservation, unsupported-claim recall and requirement recall, with a 0 false-block rate and no provider calls. `TestDevBaselineHasNoRegressions` fails on any drop. The holdout split is not recorded and is reserved for one independent evaluation.

## Profession-aware generation (#268)

`resume.GuidanceFor` reads career stage, profession focus (regulated, trades, academic or general) and career change from the profile and posting, and adds advisory lines to the resume and cover-letter prompts. It is deterministic and adds no provider call. `BuildTailorMessages` and `BuildCoverLetterMessages` are the only prompt builders, so manual generation, Documents, target roles and bot preparation receive the same guidance. Cover-letter evidence now comes from the same job-aware path as scoring (`ForCoverLetterJob`).

New resume versions freeze their PDF section priority in the render snapshot.
DOCX export uses that same saved priority, including projects, academic records,
credentials, languages and supplied links. Entries within each section retain
their original order. Live profile edits do not change exports of a saved version.
Versions without a saved section order keep their legacy DOCX layout; malformed
orders fail explicitly rather than silently reverting to another layout.

Every DOCX export, including repeat and failed attempts, records local processing
under `docx_export` through the existing server-work meter. It does not invoke a
provider or PDF renderer and does not burn credits. Without calibrated rates,
the measured work remains unpriced, not free to operate. Development-only
qualification uses `go test ./internal/benchmark -run '^TestDevBaselineHasNoRegressions$'`.
These deterministic checks do not replace independent generation-quality evaluation.

Run `go test ./internal/benchmark -run '^Test(DevelopmentQualification|DevBaseline)' -count=1 -v`
to emit the ATS_DEV report. For each of five development professions, three
synthetic cases must each recover both locations, abstain on two ambiguous or
inconsistent rows, reuse a duration across two control types and refuse four
out-of-scope or withdrawn permissions after rendering an explicit decline.
Missing required evidence and unresolved repeat controls are proxies for
potential skips and repeat prompts. Use the paired Q&A replay for observed
prompt counts. The 200 ms p95 budget covers local scoring and control checks
only. At three samples the nearest-rank p95 is the maximum. There are no
provider or browser operations in this test.
