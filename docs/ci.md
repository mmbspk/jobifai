# CI check selection

Pull requests select checks from their complete diff against the base branch,
including deleted paths. The selection is printed in the Actions job summary.

| Change | Checks |
| --- | --- |
| Frontend source | Frontend lint/build/coverage and all end-to-end specs |
| Frontend unit tests only | Frontend lint/build/coverage |
| End-to-end specs only | Changed specs, with the real server and frontend build |
| End-to-end helpers/configuration | All end-to-end specs |
| Go production code or package assets | Owning packages and reverse import/test-import dependents; all end-to-end specs |
| Go test files only | Owning Go packages |
| Shared build/CI/module files or unknown runtime assets | Full checks |
| Documentation only | Planner validation and final gate |

Go, frontend, scripts and end-to-end jobs run independently after planning. Go
tests retain race detection and coverage. Frontend coverage remains the complete
suite: it takes about 40 seconds and protects interactions across the web app.
Chromium is installed for Go checks that use it. The duplicated non-race Go
browser subset is covered by the selected race-enabled bot package suite.

## Reusing successful Go checks on a PR

A later push can reuse successful Go lint, race tests and coverage only when
their input fingerprint and selected package list match. The fingerprint covers
tracked code, Go tests, runtime assets, module/browser dependencies, CI scripts
and workflow, the Go compiler and the runner image. End-to-end specs, frontend
unit tests and external documentation are excluded because they cannot alter
those Go checks. Changes to frontend runtime source remain in the fingerprint.

The record is saved only after lint and tests succeed, contains the verified
commit and package list, and retains its coverage report. Restore uses an exact
key with no fallback prefixes, validates the record, and reports which commit
provided the successful checks. A mismatched/missing record fails the check.

Pushes to main/master and manual Actions runs always select full checks and run
Go tests fresh. PR runs cancel superseded runs on the same ref. The stable test
gate requires all selected jobs to succeed and rejects planning failures or
unexpected failed/canceled jobs; an unselected job may be skipped.

The previous full pipeline took about 33 minutes before starting end-to-end
tests, with about 26 minutes in the bot package and 13 in handlers. Go changes
that affect those packages still require their tests. Frontend/spec-only PRs and
later test-only fixes with a matching Go verification avoid that bottleneck.

Local planner verification:

    python3 -m unittest discover -s scripts -p test_ci_plan.py
    python3 scripts/ci_plan.py plan --base origin/main
    python3 scripts/ci_plan.py plan --full

The planner is conservative for unknown paths and removed packages/specs.
