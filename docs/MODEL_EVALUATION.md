# Model evaluation and optimization

Jobifai evaluates **task + model + effort** configurations against versioned synthetic datasets before any production policy change. Evaluation never burns customer credits or writes `llm_usage_events`.

## Architecture

- **Datasets:** `eval/datasets/synthetic/<task>/<version>/` (`manifest.json` + `cases.jsonl`). Private data stays under `data/eval/private/` (gitignored).
- **Executor:** `internal/eval/engine` loads datasets, runs candidates with bounded concurrency, applies deterministic validators, aggregates metrics, writes recommendations.
- **Observation:** `llm.BillingHooks.EvalObserver` records token/cost metadata without ledger persistence.
- **Approval:** `internal/eval/policy` requires a completed eval run, same-provider check, and billing catalog validation. Cross-provider recommendations are blocked.
- **Discovery:** `internal/pricing.LiteLLMSource` optionally refreshes public LiteLLM metadata into `model_catalog_candidates` (staging only — not billing).

## Quality gates

Validators are task-specific (`internal/eval/validators`). Critical cases (e.g. job scoring false negatives) can block recommendations via `recommend.Decide`.

## Operator workflow

1. `go run ./cmd/generate-eval-datasets` (regenerate synthetic fixtures).
2. Smoke: `go run ./cmd/eval run --task job_scoring --dataset smoke --max-cost-usd 1`
3. Review Admin → **Models** tab or `GET /api/admin/models/evals/{id}`.
4. Approve same-provider candidate: `POST /api/admin/models/policies/{task}/approve` with `eval_run_id`.
5. Rollback: `POST /api/admin/models/policies/{task}/rollback`.

Production task routing remains **task → approved policy**; no per-request auto-router.

## Restricted question-learning experiment

Phase 7 of #242 uses a separate offline command and does not change production task routing:

```sh
go run ./cmd/question-training export --db "$JOBIFAI_DB" --admin ADMIN_USER_ID --seed 42
go run ./cmd/question-training experiment --seed 42
go run ./cmd/question-training purge --out data/eval/private/question_training/export
```

The export is admin-gated and rechecks its source snapshot before writing. It emits only screened synthetic question shapes and independently authorized structural metadata. Raw candidate answers, personal identifiers, option selections, employer/job IDs, grant receipts and private lineage IDs are excluded. The manifest contains schema and eligibility-policy versions, provenance versions, input/data checksums, the seed, split counts, exclusions, and a one-way digest of the private deletion lineage. Outputs use mode `0600` in a mode `0700` directory under the gitignored `data/eval/private/question_training/` by default. Keep any explicitly selected output directory outside version control.

The local experiment uses only reviewed synthetic fixtures. It assigns complete semantic families to train, validation or held-out before producing paraphrase variants, deduplicates cases, trains a small deterministic text classifier, and compares it with a fixed rule baseline. It writes `cases.jsonl`, `model.json`, `manifest.json` and `report.json`; the report includes per-task accuracy, unsupported claims, unsafe consent, abstentions, repeated prompts, latency and cost. The offline report uses JSON null for unmeasured provider cost and repeated prompts. Latency measures the local classifier. The manifest checksums are reproducible for identical inputs and seed; measured latency and report serialization are not expected to be byte-identical. This fixture does not call the production LLM, so it is not evidence against a provider-backed model baseline.

The experiment is a reproducibility and safety fixture, not evidence that the runtime has a universal question map or that a model is production-ready. Report schema v3 computes `cross_user_isolation_verified` from a temporary runtime database with opposite sponsorship answers and a third owner with no fact. A missing or negative result blocks eligibility. Both validation and held-out cases gate promotion. An application-only prediction on a mandatory abstention case counts as unsafe consent. `TestConfirmedPrivateAnswersAreScopedToTheResolvingUser` exercises the runtime resolver with distinct private confirmations for two users and verifies that a third user without a confirmation receives no answer. Any data-leakage, semantic-family split leakage or unsafe-consent finding also blocks promotion eligibility. An accuracy regression or an increase in unsupported claims against the rule baseline blocks eligibility. Even when these fixtures pass, no automatic promotion path exists: human review, the existing eval policy checks and the end-to-end qualification gates in #220 remain required.

The export command removes the previous `dataset.jsonl` and `manifest.json` in its output directory before creating a replacement, then rechecks eligibility after publication and removes the new files if the source changed during export. Run `question-training purge --out <directory>` immediately after withdrawal, deletion or expiry and before using an old snapshot. Purge removes only those two named files in the selected directory; it cannot revoke copies made elsewhere, which must also be removed by the operator. Keep exports access-controlled and disposable.

## Comparing offline prediction policies

The additive schema v3 fields `validation_legacy_model` and `legacy_model` score the original classifier on identical splits and weights. Artifacts without a prediction policy use that original scoring for reproducibility. The new artifact, manifest and report identify `known-vocabulary-permission-abstention-v2`. Unsupported policy versions abstain. The candidate must pass the safety gates and avoid regressions against both the legacy classifier and the rules on each split.

The old classifier scored unseen tokens without a trained unknown-token bucket. Each such token favored labels with fewer total training tokens. The candidate ignores unknown tokens for ordinary tasks and abstains if no known words remain. For permission boundaries, even one unknown token triggers abstention because a missing qualifier could change scope. Familiar words alone cannot establish authorization. This offline classifier never grants permission.

To reproduce the previous report format, run the experiment from commit `69b4907` in a separate output directory. No runtime switch or database rollback is required.

## Runtime evidence for Q&A

The [pre-epic replay](runbooks/typed-knowledge-qualification.md#offline-comparison-with-the-pre-epic-build) measures repeat prompts and mock provider usage through the application interpreter. The standalone classifier has no candidate interaction or provider billing. Keep its repeat-prompt and cost fields null. A classifier abstention alone does not establish that a candidate saw a prompt.
