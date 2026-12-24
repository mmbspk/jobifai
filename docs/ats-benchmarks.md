# ATS benchmarks (#273)

`internal/benchmark` is an offline, deterministic harness. It makes no provider call, opens no browser and submits nothing, so it runs in CI as part of `go test ./...`.

## What it scores, by profession cohort

- **Fact preservation** — profile facts that survive DOCX export unchanged.
- **Unsupported claims** — an invented metric and credential must be blocked; the faithful profile must not be (false block rate).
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
