# ATS benchmarks (#273)

`internal/benchmark` is an offline, deterministic harness. It makes no provider call, opens no browser and submits nothing, so it runs in CI as part of `go test ./...`.

## What it scores, by profession cohort

- **Fact preservation** — profile facts that survive DOCX export unchanged.
- **Unsupported claims** — the historical baseline uses a combined mutation. The development qualification also tests each mutation separately. A missing credential, an inflated percentage and an invented month must each trigger their own blocking code. A faithful version must pass.
- **Requirement recall / false skips** — supported job requirements, including ones found only in an older role, must remain in the scoring evidence.
- **Local compute** — p95 microseconds per case, and provider calls (must be zero).

Cohorts: healthcare, finance, trades, education, administration, research, creative, technical. Each has a standard, a career-break and a sparse variant across several markets and languages. All data is synthetic; no production profile, answer or posting is used.

## Splits

Earlier CI exercised the original holdout. Its fixtures and partition are
unchanged. CI now checks metadata across all eight families and scores only
the original five development families. Non-development selectors fail closed.

The independent reserve v2 contains 24 new synthetic cases from eight
disjoint families. It is visible in the repository for reproducibility.
Do not tune against it. A checksum pins the fixtures. Ordinary builds omit
the evaluator. CI refuses evaluation even with the manual build tag.
After freezing a release revision, the release owner can run this once locally.

```sh
JOBIFAI_EVALUATE_RESERVE=v2 go test -tags ats_independent ./internal/benchmark -run '^TestIndependentReserve$' -count=1 -v
```

Record the revision and per-cohort results and retire the entire reserve after
that run regardless of outcome. This gate measures offline extraction and scoring.
Vendor parsing and live generation still require separate evidence.

## Budgets and regressions

`releaseBudgets` in `benchmark_test.go` is enforced on development cases. A failing fixture proves a violation names its cohort, and `Report.Regressions` lists per-cohort drops against a baseline, worst first. Reports include sample sizes.

## Evidence tiers

`offline_extraction` is measured here. `mock_form_replay` is the Q&A regression replay (`scripts/qa_release_replay.py`). `vendor_sandbox` is recorded as `unverified`. Abstention, repeated questions and permission safety are reported as not measured here and covered by the replay; cost per successful application needs production baselines that do not exist yet.

## Development baseline

`baseline_test.go` records the development split before #268 generation changes: all five dev cohorts score 1.0 on fact preservation, unsupported-claim recall and requirement recall, with a 0 false-block rate and no provider calls. `TestDevBaselineHasNoRegressions` fails on any drop. Only the fresh reserve v2 is eligible for independent evaluation. The earlier split has already been exercised by CI.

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
inconsistent rows, reuse a duration across two control types and check both grants and declines.
Each must render in scope, then abstain when owner, job, employer, method or
purpose changes, or permission expires or is withdrawn (14 checks per case).
Missing required evidence and unresolved repeat controls are proxies for
potential skips and repeat prompts. Use the paired Q&A replay for observed
prompt counts. The 200 ms p95 budget covers local scoring and control checks
only. At three samples the nearest-rank p95 is the maximum. There are no
provider or browser operations in this test.
