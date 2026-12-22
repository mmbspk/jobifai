# Employer history reconciliation pilot

The default is off. Set `JOBIFAI_HISTORY_RECONCILIATION=enabled` only for an approved pilot and restart the worker. Unset the variable and restart to revert to the existing scanner. Never restart a worker during a submission. Drain it first, preserve waiting applications, and investigate any unknown submission before considering a retry.

## Supported records

The LinkedIn and SEEK adapters use the shared step interpreter. The pilot observes visible, labeled controls inside a declared field group in the active form. A candidate must already be applying through an authorised workflow. Uploaded file content, job advertisements, home addresses and previous employers' answers never supply new facts.

* Work history requires the exact employer and job title. When present, explicit start and end years must agree. The only proposed value is the saved work location.
* Education requires the institution and a separate matching degree, subject or explicit year. The proposed field cannot count as its own evidence. Supported targets are the institution location, degree and field of study.
* Repeated matches, employer rejections and unsupported answers go to existing review or optional omission handling. The current owner, platform, profile record, controls and choices are rechecked. A successful write requires the expected retained value. No consent, eligibility, date or submission action is added.

The browser meter already covers the active scan and wait. Each observed group scan compares two readings 180 ms apart. A write adds a preflight and a post-write recheck. This time can increase existing browser usage. There is no new provider call, per-field fee or separate server charge for the same interval. Use the existing browser events for rollout cost comparisons.

## Manual handoff

Unstructured rows, unsupported sites, dependent typeaheads, translated labels and uncertain anchors are outside the pilot. Inspect these fields directly on the employer page. Check the actual employer, role, school and dates before correcting any value. Preserve user edits. If the result of a submission is unclear, check the employer portal before taking further action.

The browser fixtures run locally with synthetic data and intercepted pages. They do not establish vendor parser accuracy. Run the history tests with Chrome before enabling a pilot, then compare observed errors and browser time against the previous cohort. Stop for any cross-user disclosure, overwritten value, permission expansion, incorrect record assignment or duplicate submission.
