# Answer knowledge: shared question meanings and private facts

This runbook describes how application questions are answered from supplied
information without repeating a model call for every wording or every user.
It is independent of any job site: LinkedIn, SEEK and future sites all use it
through the shared step interpreter.

## Parts

| Part | Package | Shared? | Contents |
| --- | --- | --- | --- |
| Neutral contracts and renderer | `internal/answerkit` | Code only | Typed values (Unknown preserved), requirements (concept + qualifiers + scope), control specs, `Render` |
| Private fact view | `internal/facts` | No, owned per user | Rebuildable projection of profile, preferences and confirmed answers, with relationships |
| Question catalog | `internal/questions` | Yes | Sanitized question wording, normalized option labels and their meanings, verified requirement. Never answers, facts, permissions, employer/job scope or browser identifiers |
| Answering | `internal/knowledge` | Code only | Answers a neutral question from the catalog and owned facts |
| Adapter | `internal/bot/knowledge.go` | Code only | Converts a captured field to the neutral contracts and back |

## Three kinds of knowledge

| | Owned facts | Shared catalog learning | Background answering |
| --- | --- | --- | --- |
| What it is | The candidate's own profile, preferences and confirmed decisions | What a question wording means, learned from verified readings | A paid check of saved questions outside any application |
| Needs anything first? | No. The projection rebuilds itself on demand; no profile save is needed | Two users' verified readings (or an admin) before a meaning answers | Credits; runs after saves and nightly |
| Shared? | Never | Wording and meaning only, never answers | No |
| Used during an application? | Always, before any model request | When a meaning is verified | No; it only releases gaps and teaches the catalog |

An empty catalog does not mean missing information. The candidate's own
information is used on the first application after an upgrade, with an empty
catalog and a dirty or absent projection. The candidate is asked only when the
saved information truly lacks the answer, conflicts, or a permission was never
given for that exact question at that employer.

## Answering a question

The same engine serves both entry points: **Dashboard → AI Apply** (single job
submission) and the **Automation Bot** (batch runs). Both are configured by
`Manager.configureApplyEngine`, which loads the current profile with the
candidate's confirmed decisions, the mapping store, the knowledge base and the
model interpreter. The order is:

1. Deterministic profile bindings, including compound sponsorship questions
   (see Compound sponsorship) and a field of study or degree question when the
   profile has one education record. Choices must offer the saved value as shown.
2. The knowledge pass looks up the question shape in the catalog. A hit is bound
   to this application's context (`@job.country` resolves from the vacancy, and
   an unresolved placeholder fails closed). A sighting is recorded only on a hit.
   On a miss, a fixed set of unambiguous wordings is read locally (see Local
   readings) so owned facts still answer.
3. A decision the candidate confirmed for this exact question at this same
   vacancy, under an earlier attempt's listing key (see Retries and earlier listing keys).
4. Saved mappings, including reviewer-confirmed mappings saved under an
   earlier attempt's listing key.
5. The model proposal with independent verification. Its result is never fill
   authority without verification.

Within the knowledge pass:

1. Owned facts for that concept are rendered into the current control. Only one
   distinct supported rendering is used. Unknown values, conflicts, expired or
   withdrawn facts, unmatched qualifiers, conditions or scope, and any current
   option without a catalogued meaning leave the field to the existing path.
2. Work rights and sponsorship meanings must carry a country (or
   `@job.country`). They are answered only from the per-country work-rights
   row, never from the general default, and are not stored in the catalog
   without one.
3. Optional fields are answered too, at no cost, except pay: disclosing an
   expectation the employer made optional stays the candidate's choice.
4. Each fact answer is recorded in the answer history as profile information,
   with the quoted facts and the catalog entry that interpreted the question, so
   every use is visible and traceable. Fact answers (`SourceFact`) are never
   written to the mapping cache.
5. Misses continue through mapping lookup and the existing model path.

## Compound sponsorship

A Yes/No question asking whether the candidate requires sponsorship now, in
the future, or either ("Do you currently require, or might you require in the
future, sponsorship ...") is answered from the saved sponsorship answers,
without a model request:

- **Or rule:** a definite Yes for either timing answers Yes. No needs both
  timings definitely No. Anything else is unknown, and unknown never becomes No.
- **Scope rule:** the question and vacancy must resolve to the country of
  exactly one of the candidate's work-rights rows. That row answers when it
  states the timing. When the row is silent (no sponsorship flag), the general
  answer covers that timing: the candidate holds a known status there. In
  every other case the answer is missing information, and the general answer
  is never used: a country with no work-rights row, a location that names no
  recognised country ("Somewhere Remote"), an ambiguous location that names
  places in two countries ("London, Ontario"), no location at all, or two
  matching rows. The review asks for the sponsorship answer for that country.
- **Resolving the country:** country names and their usual forms match
  anywhere in the question or location, case-insensitively. For the supported
  countries (Australia, New Zealand, United States, United Kingdom, Canada,
  Germany, Ireland, France, Singapore) unambiguous cities, states and regions
  also resolve, for example "Greater Sydney Area", "Brisbane, QLD", "Munich",
  "Toronto", "Auckland" or "Austin, Texas". Names shared by places in more
  than one supported country are deliberately not listed (Perth, Wellington,
  Vancouver, Dublin, Victoria, Georgia, and the "CA" and "WA" abbreviations),
  so such a location stays unresolved unless it also names its country. Any
  other country resolves when the location names it and it matches the
  candidate's row ("Bangalore, India" with an India row). Region names that
  contain another place's name ("New South Wales", "New England", "British
  Columbia", "Northern Ireland") are read as one region and never name that
  other place.
- **Never from status text:** permanent residency, citizenship or a visa entry
  alone never answers a sponsorship question.
- **Narrow wording:** inverted questions ("able to work without sponsorship"),
  history ("have you ever required"), questions about someone else, and
  wording that also asks about legal work authorization are not read here and
  go to the checked model path. Sponsorship named as the purpose of a work
  authorization or visa is still one sponsorship question.
- **When it is missing:** the review names exactly what is missing, for
  example "whether you will require sponsorship in the future for Australia",
  and stays a missing-information request even if the model also could not
  answer.

The knowledge pass keeps its stricter rule: a shared sponsorship meaning is
answered only from the per-country row.

## Retries and earlier listing keys

Without a verified employer link, mapping and confirmation scope is the
listing. The listing key now uses the site's own listing number from the URL
(`linkedin:listing:<number>`), so a retry from a URL keeps the same key. Older
records used a per-attempt job ID instead, so the engine also looks up the
candidate's earlier attempts at the same listing (same site and listing number,
the candidate's own `apply_attempts`) and treats their keys as the same vacancy.

A confirmed decision is reused across those keys only when everything matches:
site, the listing or employer identity, the vacancy for job-dependent
questions, the exact wording (which carries any terms, purpose and method),
group, help text, control type and the set of choices (order does not matter).
It is not expired. Two different confirmed answers make it decline. This is how
a recording or identity-check permission is found again on a retry. A
permission is never broadened to another employer, another listing, changed
wording or different choices, and consent is never inferred from profile facts.
A display name alone never makes two listings the same employer.

## Local readings

On a catalog miss these wordings are read locally, with no model call, and
answered from owned facts like a catalogued meaning (bound, wording-checked and
rendered with every other rule unchanged):

- "How many years of experience do you have with <skill>?" (`skill.duration`),
  on number, text or duration-choice controls. A qualifier that narrows the
  question to a role, field, setting or clients is not a skill.
- "How many years of work (or professional) experience do you have?"
  (`experience.duration`).
- "Earliest start date" or "When can you start?" on a date control only
  (`start_date`).

A local reading is never shared, never counts as a sighting and is never
sampled. Any other wording waits for the catalog or goes to the model.

## Review categories

A review that asks for input says which kind it is (`category`, derived from
its stored reason, so existing reviews are classified too):

| Category | Label | Means |
| --- | --- | --- |
| `missing_information` | One application needs this fact | The saved information lacks the answer |
| `permission` | Permission needed | A declaration or consent without a matching explicit decision |
| `conflict` | Your saved information conflicts | The saved information allows more than one answer |
| `composition` | Written answer needed | A written response could not be composed from the profile |
| `verification` | Answer could not be checked | A model answer failed independent verification |

Technical capture, control, provider and browser problems are operational
holds and never create a review.

## Learning

- **Requirement:** the proposal prompt may state a `requirement` from the reviewed concept list.
- **Verification:** the independent verifier must return `requirement_matches: true`, and the answer itself must be verified, before the reading counts.
- **Threshold:** a meaning answers questions only after `MinConfirmations` (2) distinct users' verified readings agree. Until then it stays a `candidate`, and every user goes through the checked model path. Repeat confirmations from one user count once.
- **Admin authority:** an admin's own independently verified reading verifies a meaning at once, and an admin can approve a reviewed candidate (**Approve** on the admin page). Both are logged with the admin's email. Every other account still needs the two-user rule. Admin readings and approvals are still sampled, and a differing verified reading from anyone still disputes the meaning. A candidate whose reading was cleared by a reset cannot be approved until a new reading arrives.
- **Disputes:** a different verified reading of the same shape marks it `disputed`, and nobody reuses it until reviewed.
- **Scope:** learning is limited to factual questions, and to choice sets whose meanings are derived locally (see Option meanings below).
- **Privacy:**
  - Wording with contact details, links, long digit runs, or the user's own name, contact or employer details stays private.
  - Employer and job scope is stripped.

## Freshness

- **Dirty marker:** saving a profile, preferences or a confirmation marks the projection dirty in the same transaction.
- **Refresh:** a dirty projection is rebuilt from the authoritative sources before use. The rebuild is deterministic, runs on demand and makes no model call.
- **No stale cache:** fact answers are recomputed on every use, so nothing derived from an old fact is reused.

## Rechecking saved gaps

After a profile save or answer patch, active missing-information reviews whose
question is catalogued (or read locally) and now answered from current facts are marked outdated,
and their pre-submit deferral is released for normal re-evaluation.

- **Cost:** no model call or charge.
- **Untouched:** history, submitted answers and submission holds.
- **Timing:** the server runs the recheck in the background after the save returns. Saves made during a running recheck coalesce into one more pass.
- **Failures:** they are logged and never fail the save.
- **Same date rules as live answering:** the saved control keeps its captured
  date format (`date_format` in the saved field) and, for long dropdowns, its
  complete choices. A day, month or year box is rechecked as its caption's
  question and is released only when that box can show its part (its list
  offers the value, its width is known, and its own limits allow it). A
  whole-date control takes its captured format and ISO bounds, and a control
  with an unknown format is never released.
- **What the recheck cannot see:** a box's siblings. It releases a box whose
  own part fits; the next application still checks all three boxes together
  before filling any of them.
- **Date-like gaps without a format fail closed:** a gap whose saved control
  is a date-type input, or whose question or help text reads as a date
  question ("date", "DD/MM", "YYYY", "When could you start", "Available
  from", "expiry", "date of birth"), and that has no recorded format, is never
  released by the recheck. This covers gaps saved before formats were
  recorded. Such a gap stays until it is seen again with a format or answered.

## Derived durations

`skill.duration` (qualifier `skill`, lower-cased) and `experience.duration` are
derived from dated roles in completed calendar years:

- A skill listed under a role counts for that role's whole period. Overlapping
  roles count once. Projects without dates and the general skills list add
  nothing.
- Month-precision periods give an exact number. Year-only periods give a
  certain range (for example "2019 – 2022" is 2 to 4 years); the renderer then
  answers range options and "at least N" only when the range decides them.
- An undated or unreadable role leaves the maximum unknown.
- A role at Present counts up to today. Such facts are valid for one day, and
  a projection built on another day is rebuilt before use.

Durations are answered in years by default. A requirement may state another
unit such as months; values are never converted between units. If the
question's own wording names a time unit (days, weeks, months, years) that
differs from the answer's unit, it is neither answered from facts nor learned.
`experience.duration` is total working experience only: it is used only when
the wording clearly asks for a total, never for a role, field, industry or
tool. Thresholds are inclusive minimums ("at least N"); "more than N"
questions are not learned as thresholds.

## Option meanings

Option meanings are derived locally, with no model call: Yes/No pairs for any
concept, and for duration concepts numeric ranges ("1-2 years", "3 to 5"),
minimums ("5+", "5 or more", "more than 5"), maximums ("less than 1 year") and
exact counts. If any label in a set is not understood, the set is not learned.
One known decline label ("Prefer not to say", "Decline to answer", "I'd rather
not say" and similar fixed wording) is kept as a marked non-answer: it never
makes a set unlearnable and it is never selected. A set with only decline
labels, or more than one, is not learned.
Overlapping ranges fail closed when a value falls in more than one.
"At least N" questions are learned as Yes/No with a verified threshold.
A single choice is filled with its label as shown, commas included; in
checkbox groups, labels containing commas are refused.

### Salary bands

Pay questions with band options ("Under $60,000", "$60,000 - $79,999",
"60-80k", "$100,000+", "more than 200k p.a.") are read into amounts in the
requirement's currency (a three-letter code) and pay period (hour, week, month
or year):

- **Ends:** "X - Y" and "up to Y" include both ends, "X+" and "X or more"
  include X, "more than X" and "under Y" exclude it. In "60-80k" the suffix
  applies to both amounts.
- **Currency and period must agree:** a label naming another currency code,
  symbol or pay period, a "$" for a currency that is not a dollar, or any
  label that is not a band ("Negotiable") stops the set being learned. A
  decline label such as "Prefer not to say" is allowed and never chosen.
- **Dotted thousands are refused:** an amount with a dot followed by exactly
  three digits ("€100.000", "€12.500 per hour") is a thousands separator in
  some locales and a decimal fraction in others. The locale is never guessed,
  so such a set is neither learned nor answered, whatever the pay period.
  Meanings stored before this rule are read again from the current labels at
  answer time and refused too. One or two decimals ("€12.50") and comma
  thousands ("€100,000") are read as before.
- **Wording must name both:** the question, its help text or its options must
  name the currency (code, or a symbol such as "A$", "£" or "€") and exactly
  one pay period. A bare "$" does not say which dollar, so "Expected annual
  salary" with "$60k-80k" options is neither learned nor answered.
- **One band only:** the candidate's saved range must fit inside exactly one
  band. A range that spans two bands, or a different currency, pay period or
  basis, is asked about instead. Amounts are never converted.
- **Optional pay questions** are still never filled from facts.

## Reviewing and retiring meanings

Admins see every shared meaning under **Admin → Automation → Shared question
meanings**. Each one shows its wording, interpretation, state, confirmations,
how often it was seen, and form rejections, plus a log of recent changes.
Meanings hold question wording and interpretation only, never answers.

| State | Answers questions? | How it changes |
| --- | --- | --- |
| `candidate` | No | Becomes `verified` once two distinct users' verified readings agree, an admin's own verified reading arrives, or an admin approves it |
| `verified` | Yes | A differing verified reading, or form rejections from two distinct users, make it `disputed` |
| `disputed` | No | Only an admin reset |
| `retired` | No | Only an admin reset; learning cannot bring it back |

- **Retire** (reason required) stops a meaning answering immediately. The
  checked model path handles the question again.
- **Clear reading and re-learn** (reset) returns a retired or disputed meaning
  to `candidate`. It clears the stored reading, confirmations and rejections,
  and bumps the version. The next verified reading becomes the new candidate,
  and it is used once two distinct users agree on it (or an admin confirms or approves it). Repeating the old wrong
  reading afterwards disputes it instead of re-verifying it.
- **Sampling:** a share of catalog hits goes back through the normal model
  and verifier path, chosen deterministically per meaning, user and day. The
  default is one hit in twenty (`knowledge.DefaultSampleRate`, 5%). Admins set
  it under **Answers checked again (%)** on the same page, from 0% to 50%
  (`domain.MaxQuestionSampleRate`); 0% turns sampling off. It is stored as
  `question_meaning_settings` for the system user
  (`GET`/`PUT /api/admin/question-meanings/settings`, `sample_rate` as a share
  from 0 to 0.5). Each run reads it when it starts, so a change applies to the
  next application without a restart. A missing or out-of-range value uses
  the default. A matching reading
  adds a confirmation; a differing one disputes the meaning. Sampled hits cost a
  normal model request and are recorded as `sampled` events. Sampling compares
  readings, not answers, and a sampled call where the model states no meaning
  confirms nothing, so `sampled` counts can exceed new confirmations.
- **Form rejections:** only a visible employer validation message on the
  fresh scan after filling counts, recorded once per user, and only for fields
  the browser actually filled with the fact answer. Technical fill failures
  (detached or stale controls, unselectable options, document review stops,
  missing controls) never count.
  - LinkedIn and SEEK Adaptive: the rescan after a step that did not advance.
  - LinkedIn and SEEK Legacy: the rescan before the same step is filled again.
    The message must be on the same control (same element and question) that
    the previous fill plan filled with exactly the planned value.
  - External ATS (Greenhouse): one read-only rescan when Next was clicked
    and the same step stayed, or Submit was clicked and no confirmation
    followed. The rescan does not type, click, navigate or retry, and the
    application still stops as before. The page must still be the same
    Greenhouse tenant and job with exactly one visible application form. The
    message must be on the same control (unique element id and same
    question) that was filled with exactly the planned value, and that
    control must be a native text box, text area or single select marked
    `aria-invalid="true"`. The message must be a unique visible element in
    the form, linked from the control by `aria-describedby` or
    `aria-errormessage` and marked as an error (`role="alert"` or an `error`
    class). "Required" or "blank" messages on a filled field mean the page
    did not register the fill and never count. Radio and checkbox groups,
    custom dropdowns, rich text, split dates, embedded (iframe) forms, and
    errors shown only by position or in a form-level summary are not
    reported, because the message cannot be tied to one filled answer.

## Background answering

Saved questions are answered in the background from the profile, outside any
application, through the same proposal and independent verification path:

- **What it looks at:** active missing-information gaps, and optional
  questions seen in at least two applications. Uploads, declarations, written
  responses and unsupported controls are never sent.
- **What it does with a verified answer:** the question's meaning is learned
  into the shared catalog (same two-user rule), and a missing-information gap
  the profile can now answer is released for ordinary re-evaluation. It never
  fills a form, starts an application or submits anything.
- **Cost:** the user's own credits, billed under the task `background_answer`
  so it shows as its own line in Usage. At most 20 credits per user per UTC
  day (`bot.BackgroundDailyCredits`), and it pauses when the balance is below
  100 credits (`bot.BackgroundMinBalance`). Up to 20 questions share one
  proposal and one verification request. Saving information never fails
  because of it.
- **No repeat charges:** each question is checked once per revision of the
  saved profile and preferences (`background_answer_checks`, migration 077).
  An unchanged gap is never paid for twice; a profile change makes it eligible
  again. Provider, quota and cancellation failures mark nothing as checked.
- **When it runs:** after a profile save's free recheck, and nightly for all
  users with saved questions, on its own goroutine that shutdown waits for.
  One run per user at a time, at most 10 batches per run.
- **Duplicates:** the same question saved for another platform or employer
  shares one batch result and is not charged again.
- **Profile changes mid-run** stop the run; the save's own trigger runs again
  with current facts, so nothing is recorded against an unchecked revision.
- **Known limits:** the cap is checked before each batch, so one run can
  exceed 20 credits by at most one batch. The verified answer itself is not
  kept: a released gap is answered again by the application's normal path, so
  background answering mainly pays for catalog learning and for deciding
  whether to release a gap.

## Optional questions you can answer

**Settings → Application answers → Confirmations** has a collapsed list of
optional questions the candidate may want to answer. A question is listed when
it was left blank in at least two applications
(`applicationanswers.MinOptionalSightings`) and background answering checked it
and found nothing in the saved information to use. Answering one saves it for
future applications like any confirmed answer; dismissing removes it from the
list. These questions never hold up an application, never notify, and are not
counted as unresolved. Open optional questions no longer appear under previous
decisions.

## Measuring answer quality

**Admin → Economics → Answer quality** shows, for the chosen period:

- **Answered without a model call:** the share of answered questions that came
  from the profile, facts and shared meanings, saved mappings or documents.
  This is the main number to watch as coverage widens.
- **From facts and shared meanings:** the part of that share this knowledge
  layer contributes.
- **Model calls and credits per application:** from the usage ledger, for the
  same application attempts.
- **Questions by outcome** and **why questions were not answered:** asked the
  candidate (missing information, permission, verification, composition),
  technical holds and failures, by reason.
- **Applications by outcome** and **shared meanings** by state, with sightings,
  samples and form rejections.

Each question counts once per application attempt, with its final outcome
(`answer_outcomes`, migration 076). Only an opaque field key, the outcome and
the reason are stored: never question text, answers or facts.

## Dates, rich-text editors and the accessibility check

These adapters decide how a captured control takes a fact answer. Each one
fails closed: anything it cannot establish leaves the field to the existing
path (mapping, the checked model path or asking the candidate).

**Date controls** take facts of kind date only: the earliest start date and,
per country, the visa expiry date, when saved as an exact date. Wording such as
"As soon as possible" never fills a date control.

- **Native date inputs** take the ISO date (YYYY-MM-DD). Their `min` and `max`
  are inclusive bounds; a date outside them, a bound that is not an ISO date,
  or a step other than one day is not filled.
- **Typed date fields and custom date pickers** are filled only when the
  placeholder, label or help text names the format with day, month and
  four-digit year tokens, such as "DD/MM/YYYY", "MM-DD-YYYY" or "D.M.YYYY".
  Day and month order is never guessed from the locale or an example date.
- **Unknown formats** are never filled from facts: a calendar-style input with
  no stated format, two different stated formats, tokens that cannot be read
  ("jj/mm/aaaa", two-digit years), month-only formats ("MM/YYYY"), and native
  month, week, time and date-time inputs. An HTML `pattern` also stops the fill.
- **Split day, month and year boxes** share the question of their caption
  (fieldset legend or group heading), so the three boxes have one catalog
  meaning and "Day" is never a question on its own. They are filled only when
  the caption has exactly one day, one month and one year box and every box can
  show the same date: month lists must offer all twelve months by full name,
  short name or number, typed boxes need a stated width ("DD") unless they are
  numeric or a year, and list boxes must offer the value. Otherwise none of
  them is filled from facts. Day lists (31 choices) and long year lists are
  read from their complete choices, up to `domain.MaxAnswerFieldOptions` (512)
  and 16 KB of labels, the same budget used to show a long dropdown's full
  choices to interpretation. The stored snapshot stays compact and the full
  option hash is unchanged. A longer list is not filled from facts.
- **All three or none:** a box is filled from facts only when the same plan
  fills its two siblings from facts with the same date and meaning. If one box
  is answered another way or left for review, the fact answers for the others
  are withdrawn and the boxes wait for review with their own reason,
  `incomplete_date` ("Jobifai could not fill every part of this date from your
  saved information; this application was deferred"). Answer quality counts it
  separately as "Date only partly answerable".
- **Partly filled dates:** the boxes of a date count as filled only after all
  three are filled and each still shows its part (a picker that resets the day
  when the year changes fails the date). If any box fails, the remaining boxes
  are not filled and every box of the date is reported as failed: nothing is
  recorded as answered, no form rejection is reported against the meaning, and
  the step stops. Values already set are left as they are, never cleared or
  rolled back. On the next scan a box that shows a value blocks fact answers
  for the whole date, because values are never read back; the date is then
  handled by the existing path. Controls recovered by form structure recovery
  are checked again the same way, with the read-only check their own fill ends
  with. A filler that cannot check its controls again fills no box of a split
  date from facts.
- **Checked after filling:** a typed date must still show the requested value
  shortly after the fill, so a picker that reformats or clears it counts as a
  failed fill. An ISO date proposed by another path for a field that states a
  different format is rejected before filling.

**Rich-text editors** (contenteditable editors found by form structure
recovery) take plain factual text only:

- An editor recovered as a single text answer is a textarea control. The value
  must be one line without surrounding spaces, and after filling the editor's
  visible text must equal it exactly.
- Editors recovered as written responses stay composition. Written responses
  and declarations are never filled from facts.

**Accessibility cross-check:** before a fact answer is used, the control's
explicit ARIA name (`aria-labelledby` or `aria-label`) must agree with the
captured caption, meaning one's words appear together and in order in the
other's (a name that adds a hint still agrees). Its ARIA role must suit the
control kind: a textbox for text, a combobox or listbox for a list, radio roles
for radio groups, a checkbox, switch or group role for checkbox groups, and so
on. A checkbox group's name and role are read only from a fieldset or
`role="group"` owner that holds every option; an option's own name never names
the group. A disagreement means the caption may belong to
another control, so the fact answer is not used. Controls with no ARIA name or
role are not affected. The check reads attributes already captured with the
form; it makes no model call and no extra browser request.

## Answering while an application waits

When a required question only the candidate can answer (missing information,
a permission or declaration, or conflicting saved information) blocks an
application, the application waits instead of failing. AI Apply and the
Automation Bot use the same coordinator (`internal/applicationinput`); the
contract is in `docs/design/pending-application-input.md`.

- **Saved first:** the request is stored (`application_input_requests` and
  `application_input_jobs`, migration 078) and linked to the existing answer
  review before it is shown. The review stays the only authority for the
  answer. Equivalent questions (one review group, so the same employer,
  country and choices) link more applications to one request; permissions for
  different employers stay separate.
- **Holding the tab:** the application keeps its own tab at the blocked step
  for the response window (default 3 minutes, 2 to 5 in
  `application_input_settings` per user). Nothing on the page is changed and
  no model is called while waiting. Browser time is not billed and the AI
  Apply working time limit is paused.
- **Answer:** saved through the review confirmation path in the same
  transaction as the request (revision checked, original choices only). A
  permission is saved as a scoped permission, never as general information
  and never for every employer. The held application then re-checks the
  profile (only answers may have changed), preferences, job identity, that the
  tab is open and that the question still has the same choices (read with the
  same scanner that captured it, legacy or adaptive), and
  re-interprets the step. Anything stale ends as a deferral with the answer
  kept for a retry; nothing is replayed blindly.
- **Answer without reuse:** it is saved for that question and employer only.
  The application continues if the answer path picks it up when the step is
  read again; if the same question still blocks, the application is deferred
  for a retry rather than asking the candidate twice.
- **Answer later, timeout, stop, logout, restart:** the tab is released and the
  request stays deferred. The job is listed with questions to answer, not in
  Cannot Apply, and is not retried in the same run. A restart turns live waits
  into deferrals at startup.
- **Skip:** the application is released as skipped by the candidate and is
  listed with skipped jobs.
- **Retry:** after all questions for a released listing are answered, Retry
  queues that verified listing once through the normal evaluation and apply
  queue, even when separate attempts have different internal job IDs, and
  closes its related question cards. If the Automation Bot is already running,
  it reads this queue on its next run. Retry does not reopen the released tab
  or submit an application immediately.
- **Confirmed completion:** a submitted or already-applied outcome closes
  retry cards for the same user and verified platform listing, even if a new
  attempt generated a different internal job ID. Manual Mark Applied does the
  same. A shared question remains open for other listings. Applied history is
  reconciled on startup to repair older cards. An uncertain submission keeps
  its hold and must be resolved before another attempt.
- **Ceiling:** at most 3 live waiting applications per user (`max_waiting`,
  1 to 5), further bounded by browser workers (`bot.BrowserWorkersPerUser`:
  one bot run and one AI Apply). At the ceiling, new applications are not
  started (intake paused) and start again when a slot frees.
- **Submission policy is unchanged:** answering never approves an application
  or enables automatic submission.
- **Privacy:** logs carry request and job IDs and release reasons, never the
  question's answer.

## Not included yet

- Option sets other than Yes/No, durations and salary bands. Unknown decline
  wording and sets with more than one decline label stay refused.
- Date pickers that are read-only, that only accept a selection from their
  calendar, or that are autocomplete controls. They have no captured semantics
  that say which day a click or suggestion means, so they are not filled from
  facts. Day and month order is still never taken from a locale.
- Split dates with a list longer than 512 choices or 16 KB of labels.
- Completing a partly filled split date. Box values are never read back, so a
  date left partly filled by a failed step is not completed from facts.
- Background answering does not yet pass a saved control's date format to its
  model proposal; only the free recheck uses it.
- Pay amounts written with dotted thousands ("€100.000"), even on sites whose
  locale uses them.
- Meanings learned for rich-text editors while they were still classified as
  text controls may need to be learned again as textarea controls. ARIA name
  agreement stays the containment rule above.
- Local readings cover only the wordings listed above; other paraphrases need
  a verified catalog meaning or the model. There is no precomputed map of
  every question.
- Sponsorship needs a work-rights row for the vacancy's country. A candidate
  who saved only the general sponsorship answers is asked for the sponsorship
  answer for that country.
- Relocation, travel and similar open conditions are not saved facts and are
  always checked by the model.
- Earlier listing keys are recovered only for the same listing number. A
  confirmation saved at another listing of the same employer under a listing
  key is not reused, because a display name cannot prove the employer.
- Reviewer-confirmed mappings without a confirmed-answer record still need a
  confirmed decision before they fill a declaration.
- Form-rejection reporting on Greenhouse for radio and checkbox groups,
  custom dropdowns, rich text, split dates and embedded (iframe) forms, and
  for errors not linked to their control. The supported markup was checked
  on local representative pages only, not on live Greenhouse forms.
- Waiting applications: questions found only after filling (an employer
  rejecting an answer after bounded correction) and on legacy repair paths
  are saved as deferred requests, not held live. One bot run has one browser
  worker, so while its application waits, the run's other browser work waits
  too.
