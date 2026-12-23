# LLM billing architecture

## Layers

1. **Model catalog** (`internal/pricing`) — priced models, aliases, cache/batch rates, conservative fallback for unknown IDs.
2. **Task policy** (`internal/llmpolicy`) — resolves provider/model from global config, legacy `task_models`, and optional approved admin policies.
3. **Evaluation** (`internal/eval`) — offline admin runs stored in `model_eval_runs` / `model_eval_results` (datasets live outside git).
4. **Usage ledger** (`llm_usage_events` + `internal/usage`) — append-only billing events with price snapshots.

## Cost and credits

- **Raw provider cost** is computed at call time from catalog snapshot → `raw_cost_usd_micro`.
- **Loaded cost** = raw × (1 + service markup) + per-call fee (one fee per successful logical operation).
- **Credits** = loaded USD × `CreditsPerUSD` (minimum 1 when billable).
- Each LLM event snapshots `pricing_status`: `priced` means a catalog entry was resolved, `estimated` means the catalog's conservative unknown-model fallback was used, and `unpriced` means no provider price was applied. Admin Economics separates priced and fallback-estimated raw amounts and shows unpriced event counts. Fallback amounts are estimates, not invoices.
- Every successful provider attempt is recorded with its `operation_id` and unique `attempt_id`, so retries retain their individual raw and markup-loaded costs. The per-call fee, quota burn, and compatibility usage-total update apply only to the first successful attempt of a logical operation. Duplicate delivery of the same attempt is idempotent; cache hits do not create provider-attempt events.
- Admin Economics' scenario calculator uses only operator-entered assumptions for volume, cache hits, retries, browser time, renders, and optional calibrated server rates. It presents raw estimates for planning, not invoices or user charges; blank inputs remain unspecified, and no default server-compute rate is implied.

Legacy `usage_totals` remains updated for compatibility; historical rows are not backfilled into events.

## Ollama (local)

Ollama calls are recorded in `llm_usage_events` for telemetry (task, user, model, tokens when reported, job/run IDs, latency, success). Provider raw cost and credits are recorded as zero because no provider rate is applied; `pricing_status` is `unpriced` and `pricing_source` is `local/ollama`. This is not a measurement of local compute cost. Do not interpret it as evidence that local inference is cost-free.

## Reconciliation and rollback

The ledger reconciliation test (`TestLedger_PricingStatusDistinguishesZeroFromUnpriced`) records a catalog-priced call, an unknown-model fallback estimate, and a local Ollama call, then verifies their status and amount snapshots independently. To reconcile a deployment, compare Admin Economics' priced and estimated raw amounts with the corresponding `llm_usage_events` sums for the same period; inspect `pricing_status='unpriced'` separately. No production baseline or local-compute rate is implied by these values.

Migration `083_llm_pricing_status.sql` is additive and backfills from the existing `pricing_source`: fallback entries become `estimated`, known sources become `priced`, and blank/local sources become `unpriced`. Rolling back this migration removes only the derived `pricing_status` column; the original pricing source and cost snapshots remain intact, so reapplying the migration reconstructs the status.

Migration `085_llm_attempt_attribution.sql` adds operation/attempt attribution and backfills operation IDs from historical idempotency keys. Rolling it back removes only those attribution columns and index; existing event costs and quota data remain unchanged.

Migration `086_llm_logical_operation_attribution.sql` adds the logical-operation marker used to ensure only one successful attempt updates usage totals and burns quota. Its rollback removes only that marker.

## Operator workflow: evaluate a new model

1. Refresh/discover model in catalog (builtin or optional external source).
2. Mark candidate in admin model policy (not auto-promoted).
3. Run Jobifai eval dataset for the task (`model_eval_runs`).
4. Inspect failed cases and deterministic validators.
5. Compare incumbent vs challenger cost/quality.
6. Approve policy row (`state=approved`) or rollback via audit JSON.
7. Monitor economics admin dashboards.

## Privacy

Events store task, models, tokens, costs, and IDs only — never prompts, resumes, or answers.

## Environment

- Optional future: `LITELLM_ENABLED`, `LITELLM_BASE_URL`, secret `litellm_virtual_key` in secrets store (disabled by default).
