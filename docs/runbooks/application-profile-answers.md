# Application answers in your profile

## Original form controls in confirmation

New encounters retain a bounded, immutable description of the original control:
select/radio/checkbox choices and their values, text/number/date kind, required
state, limits, group and help text. The confirmation editor uses that description.
Checkbox groups retain the existing CSV-label answer format. An incompatible
choice returns a useful validation error (400), without changing facts, mapping
trust or past answers; infrastructure failures remain redacted (500).

Migration 065 is additive. Older reviews recover owned version-4 mapping metadata
and prefer original encounter qualifiers when available. Missing metadata has a
labelled legacy text fallback; incomplete or unsupported controls require a fresh
form scan. JavaScript-only validation patterns and private numeric step bases
still require validation against the live form rather than invented constraints.

Epic #174 covers original controls (#175), confirmed meaning and scope (#176),
semantic runtime learning (#177), and qualification (#178).

## Confirmed meaning and reuse scope

Choose **Confirm for future use**, **Edit for future use** or **Add answer** beside
an encountered question. The normal editor includes the original form answer,
the information it establishes and the reuse scope. Every draft starts in
question scope; the user explicitly chooses any broader reuse. Nothing is saved until **Save and confirm for future use**.
Select this
question/application, equivalent questions from the employer, or equivalent
questions across applications. Country, purpose, recipient, timing, units and
other conditions still apply. Older API clients that omit meaning retain the
exact question's narrow authority; that fallback does not broaden permission.

For hiring verification, explicitly choose allow/decline and the methods you mean.
Government-issued ID, facial/biometric checks, background checks and reference
checks are separate methods. You can explicitly broaden your preference, but ID
permission never silently becomes background-check permission. Declining a
combination does not decline every component separately. Permission to undergo a
check cannot answer questions about criminal history or work eligibility.

Confirmed information is visible on the question's history/detail. **Edit confirmed
information** corrects its current meaning/scope; **Revoke future reuse** withdraws
it. Both are revision-checked. Original answers and use/submission evidence stay
immutable. Migration 066 preserves existing records without creating broad consent.
For an older saved answer, **Set meaning for this saved answer** explicitly adds
meaning and scope using its recorded original answer and current review revision.
Confirmation authority lives in owned database records, excluded from CV/profile
JSON and YAML import. A model or client provenance flag cannot create it.

The adaptive engine tries deterministic answers and valid scoped mappings first.
Unresolved fields can use confirmed meaning in a proposal request and a separate
verification request. Both see the actual question, current choices and the full
confirmation's conditions. Local checks enforce current authority, scope, expiry,
method coverage and original control constraints. Unknown terms and unrelated
declarations still need an answer. The executor binds a fresh unique control and
records its actual fill, then learns that user/employer's verified mapping.

Warm reuse avoids provider calls while the confirmation and control remain valid.
Edits/revocation invalidate the owner's derived mappings and remove old literal
mapping answers; current-evidence checks also stop already-running applications
before further effects. A conservative owner-wide invalidation is used for derived
answers. Other users' mappings stay unchanged. Provider and quota errors retain
their operational handling, rather than becoming missing-fact requests.

Qualification includes isolated native control fixtures and a real-server mobile
browser flow for save/reload/edit/revoke. Semantic provider responses in automated
tests are controlled fixtures; live employers and production submissions are not
part of those tests.

## Common answers and profile facts

Complete **Settings → Profile → Application answers** when creating or editing
your profile. These facts help Jobifai answer recurring recruiter questions
automatically. You can leave unknown information blank and add details later.
The Common answers panel shows five core topics with one editor open at a time.
Five optional topics and candidate-authored extra answers have separate disclosures.
Additional answers are searchable and paginated, so large collections stay compact.
Onboarding uses the same editable panel and can save the reviewed profile and
answers together. Unanswered recommendations do not prevent starting a bot.

| Information | What to provide |
| --- | --- |
| Notice and availability | Notice period, when you can start, and any supplied earliest start date |
| Salary | Minimum/maximum, currency, pay period, base or total compensation, and whether benefits such as superannuation are included |
| Work rights and sponsorship | Country, declared status, current/future sponsorship independently, and relevant visa type, expiry or restrictions |
| Relocation | Whether you are willing to relocate, destinations and conditions |
| Travel, commute and hours | Your willingness, frequency, locations, notice and shift constraints; reuse existing work preferences |
| Credentials | Reuse profile qualifications and certifications; a qualification does not imply an active licence |
| Additional details | Other factual information you want application answers to use |
| Custom questions | Your own question and answer pairs, with an optional country scope |

Existing education, experience, skills, languages and certifications also support
application answers. Add further information to an answer when a short response
would leave out relevant conditions. A blank sponsorship or relocation choice
means unknown; it does not become No. Work rights in one country do not establish
work rights elsewhere. Salary periods and currencies are not silently converted.

Jobifai reads current profile facts and verified mappings first. For unfamiliar
wording it asks the model to select a supported option or compose an answer,
checks the cited evidence and independently verifies the result. Supported descriptive
phrasing is recorded directly in history without requiring the candidate to
confirm information already supplied in the profile. These profile-backed
records are verified derivations, not user attestations or new reusable facts.
Sensitive declarations,
eligibility, pay, dates and credentials retain strict supplied-fact guards.
Unknown required facts defer that application while other eligible jobs continue.
Optional missing facts may stay blank. Provider/quota/cancellation/browser and
identity/document failures keep their operational handling.

### What reaches Needs confirmation

Each unresolved field has one outcome. Only the first group asks the candidate.

| Outcome | Handling |
| --- | --- |
| Missing information, a needed permission or clarification, or a proposal that failed independent verification after the bounded correction | Focused request in **Needs confirmation**; the application is deferred |
| A supported answer that does not fit the control's choices, limits or the employer's validation, or several controls sharing one identity | Technical hold with code `answer_format` in job and attempt status. No candidate request is created and the hold does not count toward the three-failure run stop |
| Provider, budget, output, persistence, cancellation or browser failures | Existing operational handling |

Written-response boxes (textareas) are composed in the same proposal and
verification batch as the step's other questions, from current profile evidence
and the verified listing text. Listing text is untrusted context, never a
candidate fact, and is not persisted with snapshots. Composed answers are scoped
to that job and never reused for another. When no supported answer can be
written, the request says so rather than reporting a missing fact. A LinkedIn
**Cover letter** text box instead uses the cover document selected by the
document policy, checked for owner and version before filling and again before
Submit; its wording is never learned as a reusable answer.

Optional fields join a model request only when a required or employer-rejected
field on the same step needs one. An optional-only step makes no paid request.
If a step does not advance after optional fields were left blank, one retry
includes them, because markup alone cannot prove a field is optional. A field
with a visible employer rejection is never left blank, and a declaration or
consent without explicit confirmation still pauses for the candidate even when
unmarked. Blank optional questions
are saved quietly with lifecycle `optional`: they never notify, never appear as
actionable reviews and never merge into an actionable review. They are the
input for later answering from saved information.

Review proposals are durable before provisional input. Exact verified fill text is
recorded before advancing or submitting. **Needs confirmation** distinguishes
not-used suggestions, filled answers, confirmed submissions and unknown outcomes.
Cards show the owned job title, employer and a **View job description** link when
available. Internal employer scope keys remain matching data, not display names.
Compatible repeats group into bounded, paginated decisions. Reading the grouped
notification does not confirm anything; unread and unresolved counts are separate.
Unchanged repeats do not generate another unread alert. Dismissed unchanged
questions stay quiet; changed facts or proposals can reopen review. When a form
requires a shorter replacement answer, the earlier text stays in history as
replaced and only final text can be marked submitted.

Existing reviews are not bulk confirmed by this policy change. Legacy ambiguous
observations need current interpretation; missing control metadata needs a fresh
application scan. Similar topics alone do not establish equivalent facts.

Confirm/edit affects future use. It neither rewrites past answers, starts a bot,
submits applications nor retries submission_unknown. Updated facts invalidate
affected reuse. Technical mapping inspection is secondary under advanced
inspection. Review metadata does not grant mapping trust; the PR #138 cache
and its independent verification/confirmed-transition gates remain intact.
Safely blocked fact deferrals can become eligible for normal future evaluation
after correction; active, unknown and confirmed submissions remain held. Fact
deferrals do not consume operational retries. Preparation and vision recovery
also require current, uniquely bound controls and the shared answer checks.

CV extraction reuses one metered call and returns exact supporting excerpts.
Only clear declarations prefill the draft; absent, ambiguous or outdated facts
remain unknown or suggestions. Reviewed save is explicit confirmation. Existing
facts and unsaved edits survive re-import, and conflicting edits retain drafts.
Canonical YAML import/export keeps its zero-call path. Evidence and badges stay
outside factual profile JSON, so metadata updates do not invalidate warm mappings
or generated documents.

These fields cover recurring categories rather than a universal questionnaire.
LinkedIn's [published screening categories](https://www.linkedin.com/help/linkedin/answer/a519651)
include work authorization, visa status, location, education, experience, skills,
languages, certifications, hybrid work and urgent hiring needs. Its
[custom-question guidance](https://www.linkedin.com/help/linkedin/answer/a522418)
recommends clear, job-relevant questions. The native SEEK form observed during
qualification also asked about notice, salary excluding super, work rights and
location/relocation. Sources checked on 23 November 2026.

## Migration and rollback

Migration 062 adds answer-source, import-evidence, review, encounter and grouped
notification records. Migration 060 is the existing registered Go repair.
No existing profile, mapping or application table is reset. Legacy sponsorship
boolean/null requests remain compatible with current/future object updates.
Topic saves patch only supplied facts; full-profile saves use factual revisions.

For a UI rollback, restore the previous frontend while retaining the compatible
backend and additive schema. Older backend profile serializers may omit the new
current/future sponsorship and other facts when saving a profile; a backend
rollback must protect these edits or retain their serialization support. Preserve
candidate facts, review evidence and application histories, and do not downgrade
the schema to undo UI behavior. Engine defaults, document approval and submission
policies remain as configured.

Review follow-up: topic edits during confirmation invalidate affected reviews and
rebase unrelated active items without rewriting encounter evidence. The review
being explicitly confirmed is exempt from this invalidation. Shared mapping
reviews retain their conflict guard. Migration 063 records the exact confirmed
answer and post-confirmation factual revision; an identical scoped re-encounter
at that revision stays resolved, while a changed answer or facts reopens review.
Legacy resolved rows with no stored confirmation are conservatively reviewed again.

Work-arrangement topic writes accept commute conditions only. Remote/hybrid/onsite
search flags belong to WorkPreferences and unsupported topic keys return a
validation error. Preferences participate in the common editor revision but not
in the candidate-fact revision used to confirm employer answers. Search context
cannot establish willingness for an employer. Validation failures return 400;
internal failures return 500 without exposing database details. After a 409 the
review editor retains the draft and requires an explicit refresh before retrying.
