# Adaptive application step transaction

Parent: [adaptive engine #127](https://github.com/mmbspk/jobifai/issues/127).
Live regression: [#228](https://github.com/mmbspk/jobifai/issues/228).
Release qualification: [#220](https://github.com/mmbspk/jobifai/issues/220).
Control-identity redesign: [#230](https://github.com/mmbspk/jobifai/issues/230).

## What the live sequence proved

On 2026-12-15, a LinkedIn questions step reused a newly confirmed answer and
filled the known required controls. A semantic field signature was shared by
multiple controls that the scanner marked optional. The interpreter first held
the step as `duplicate_control`. Letting those optional controls remain blank
removed that hold, but the next attempt clicked Review and saw no progress or
final-review signal. The application was not submitted. The existing logs did
not establish whether the page rejected a blank control or ignored the click.

The navigation helper at that time dispatched JavaScript `PointerEvent` and
`MouseEvent` objects and returned success after dispatch. Those events have
`isTrusted=false`. A successful dispatch did not prove that the site accepted
the navigation action. A browser fixture that requires trusted input now
exercises this failure mode. This is a confirmed code defect; whether it was
the only cause of the live non-advance still needs a fresh observed attempt.

## Separate identities

The engine must keep these identities distinct:

| Identity | Purpose | Must not imply |
| --- | --- | --- |
| Listing and applicant session | Authorize actions in the intended application | A question is answered |
| Question meaning | Select facts or a scoped confirmed decision | A particular DOM control is unique |
| Control instance | Locate exactly one editable control in the current step | Its answer is semantically supported |
| Step state | Prove advancement or observed validation after navigation | A click alone succeeded |

`FieldSignature` currently contains semantic text and control constraints. It
is useful for compatible answer lookup, but equal signatures do not identify
one physical control. `Ref` is unique only inside one snapshot, while
`ControlID` can be reused by the page. The interpreter's duplicate check and
`currentAdaptiveControl` both reveal this overloaded identity. A future
control-instance key must be based on the current owned form, structural owner,
accessibility relationship, and observed control attributes. It must be
revalidated after rerender, never reused across steps as answer authority.

## Transaction contract

1. **Capture:** scope to the verified application and read current controls,
   choices, constraints, requiredness evidence, validation, and navigation
   actions. Keep candidate-entered values out of persistent snapshots.
2. **Resolve:** derive an answer from current candidate facts or a scoped
   confirmation. Match the actual control type and options. Ambiguous meaning
   requests candidate input; ambiguous physical control identity is a
   technical hold, never a request to repeat a known fact.
3. **Bind and fill:** find one current control instance, check it still means
   the same question, send appropriate browser input, and verify the retained
   value. A verified answer may be learned as answer evidence; it is not yet
   evidence that the employer accepted the step.
4. **Navigate:** identify one enabled Next/Continue/Review action in the owned
   form. Recheck listing ownership, answer facts, button identity, visibility,
   and physical hit target after hover or scroll. Send one trusted browser
   press. Never dispatch a Submit action through navigation selection.
5. **Reconcile:** observe a changed active step, a scoped review/Submit control,
   or visible validation. A changed conditional form gets a fresh snapshot and
   interpretation. An unchanged page with no attributable validation is a
   technical stall with diagnostics. A click returning without an error is not
   advancement. No navigation retry may produce a second press without a new
   verified state and explicit bound.
6. **Submit:** retain the separate durable intent, current identity/document
   checks, one native press, and positive submission confirmation. An uncertain
   outcome stays unknown for reconciliation.

The current local change implements the trusted, revalidated navigation press
and observes either progress or a scoped review action. It also records bounded
post-click state when those signals are absent. The control-instance and
requiredness model above remains work for #230; the optional-duplicate rule is
an interim safe omission, not proof that a particular employer will accept the
step.

## Qualification matrix

Sanitized browser fixtures should cover identical labels in separate owners,
reused DOM IDs, changing controls after hover, hidden or overlaid actions,
untrusted-event rejection, optional and required duplicate controls, employer
validation after a blank field, delayed review rendering, missing progress
values, altered review headings, and a Submit-looking button carrying a stale
Next marker. Run the complete capture → resolve → fill → navigate → reconcile
path for each case. Assert that no test clicks Submit unless its durable guard
and confirmation contract is specifically under test.

For a live failure, retain the attempt outcome and privacy-safe counts/markers:
previous/current progress, selected action kind, active control signatures,
validation markers, and whether a review action appeared. Capture raw page
content only through the existing private opt-in diagnostic path. Do not infer
the employer's validation reason from a timeout alone.
