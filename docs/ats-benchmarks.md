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
