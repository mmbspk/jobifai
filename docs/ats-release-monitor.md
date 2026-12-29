# ATS rollout decision record

Status is **hold**. This is an operator procedure. No production snapshot,
independent evaluation, pilot or sign-off has been supplied.

## Before enabling a capability

The release lead records the revision, named operators, approved pilot cohort,
UTC cutover, forecast, snapshot date and feedback observation horizon. Use an
access-controlled consistent SQLite backup with migrations through 084. Use
separate isolated pilot snapshots if comparing cohorts. The monitor aggregates
the whole snapshot. Do not distribute the snapshot or feedback.

```sh
python3 scripts/qa_release_monitor.py --snapshot pilot.db --rollout 2026-12-01 --days 7 --ats
```

The dates are illustrative. Compare adjacent half-open UTC windows of equal
length. Omit --ats for the original Q&A report. The monitor opens a read-only
transaction. A missing table stops the comparison. Require complete windows
and the same follow-up time for feedback. Record the export cutoff separately.

* Review `unmatched_feedback_count` when `unmatched_feedback` appears. These
  rows did not match the exact owner, application and saved document versions
  in either observation window. Check export dates and version links privately.
  Do not count unmatched rows as negative outcomes or relax ownership checks.
* Confirmed submissions use all attempts started in the window, including
  retries. Uncertain attempts require investigation before retry. These are
  distinct from applications counted by applied date.
* Optional --feedback accepts a restricted local JSON array of consenting
  candidate observations. Each object contains user_id, application_id,
  resume_id and letter_id (null for an absent document), plus optional
  parsing_error, recruiter_response and interview booleans. Omit unknowns.
  Supply only current observations, exclude withdrawals and delete temporary
  exports per retention policy. Use opaque internal IDs only. No names or text.
  Only exact owner/application/version tuples with at least one valid version
  qualify. Track unlinked applications as applications minus version_linked.
  Report each yes count over its known denominator alongside unknowns. No
  inference from silence or rejection, causal attribution or training reuse.
* Finance supplies --forecast as a JSON array of unique objects such as
  `{"kind":"ai","stage":"apply","micro_usd":100}` for after-window totals
  from the cost mix calculator. Resource stages use kind resource and work
  category or resource type. Include all expected stages. Check the costs
  array for unexpected stages manually. Priced raw event totals include failures
  and AI cache reads. Unpriced and estimated rows prevent complete reconciliation.
  Wall milliseconds may overlap. Keep calibrated server scenarios separate.
  The priced subtotal per confirmation is a window ratio including background
  work. It is neither marginal cost nor a charge. The monitor itself consumes
  only local CPU and disk reads.

With `--ats`, read `rollout_alerts` alongside the two windows. Compare
confirmed attempts, repeated requests and parsing errors as proportions.
Low sample alerts apply below 30 observations in either window. Unknown
feedback is excluded from rate denominators. Review missing forecasts,
unplanned stages, incomplete pricing, uncertain attempts and missing document
links with the appropriate operator. An empty list still requires a manual
safety review, rollback rehearsal and release sign-off.

## Stop and recovery

* Q&A on-call stops on any wrong reuse, crossed owner, revoked permission,
  duplicate submission, lost wait or invented fact. Drain workers, preserve
  pending jobs, reconcile uncertain submissions manually and restore the
  previously validated compatible worker and API build.
* Automation on-call disables history reconciliation by unsetting
  JOBIFAI_HISTORY_RECONCILIATION and restarting drained workers at the first
  wrong binding. Scoring owner sets JOBIFAI_SCORING_EVIDENCE=legacy for any
  confirmed false skip. Document owner restores the previous compatible
  generation, readiness and export build on any wrong version or lost field.
  Keep strict upload protections or pause uploads. Never downgrade the database.
* Investigate `unit_cost_increase` when priced micro-USD per confirmed submission
  increases between windows. `unit_cost_unverified` indicates different or missing
  measured stages, incomplete pricing or no confirmations in either window.
  Check forecast coverage separately. Window totals include failed work and do
  not establish causation or individual application costs.
* Finance holds expansion on any over_budget or incomplete alert, missing
  forecast stage or uncalibrated server cost. Release lead holds on a rise in
  repeats per request, lower confirmed share or higher observed parse-error
  share until investigated. Require at least 30 attempts and 30 known
  observations per compared metric per window before expansion. These are
  proposed pilot gates, not statistical evidence of improvement.

Before sign-off rehearse reverting on an isolated copy. Compare confirmation,
pending application and document version IDs and contents before and after,
then resume a synthetic wait exactly once. Attach redacted counts and CI,
paired replay, development and independent evaluation results. Record operator
names, exceptions and the decision. A read-only monitor test proves snapshot
preservation only. It does not qualify the application rollback.
