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

## Answering a question

1. The interpreter tries deterministic profile bindings first, unchanged.
2. The knowledge pass looks up the question shape in the catalog. A hit is bound
   to this application's context (`@job.country` resolves from the vacancy, and
   an unresolved placeholder fails closed). A sighting is recorded only on a hit.
3. Owned facts for that concept are rendered into the current control. Only one
   distinct supported rendering is used. Unknown values, conflicts, expired or
   withdrawn facts, unmatched qualifiers, conditions or scope, and any current
   option without a catalogued meaning leave the field to the existing path.
4. Work rights and sponsorship meanings must carry a country (or
   `@job.country`). They are answered only from the per-country work-rights
   row, never from the general default, and are not stored in the catalog
   without one.
5. Optional fields are answered too, at no cost, except pay: disclosing an
   expectation the employer made optional stays the candidate's choice.
6. Each fact answer is recorded in the answer history as profile information,
   with the quoted facts and the catalog entry that interpreted the question, so
   every use is visible and traceable. Fact answers (`SourceFact`) are never
   written to the mapping cache.
7. Misses continue through mapping lookup and the existing model path.

## Learning

- **Requirement:** the proposal prompt may state a `requirement` from the reviewed concept list.
- **Verification:** the independent verifier must return `requirement_matches: true`, and the answer itself must be verified, before the reading counts.
- **Threshold:** a meaning answers questions only after `MinConfirmations` (2) distinct users' verified readings agree. Until then it stays a `candidate`, and every user goes through the checked model path. Repeat confirmations from one user count once.
- **Disputes:** a different verified reading of the same shape marks it `disputed`, and nobody reuses it until reviewed.
- **Scope:** learning is limited to non-threshold factual questions, and to choice sets whose meaning is locally certain (Yes/No).
- **Privacy:**
  - Wording with contact details, links, long digit runs, or the user's own name, contact or employer details stays private.
  - Employer and job scope is stripped.

## Freshness

- **Dirty marker:** saving a profile, preferences or a confirmation marks the projection dirty in the same transaction.
- **Refresh:** a dirty projection is rebuilt from the authoritative sources before use. The rebuild is deterministic, runs on demand and makes no model call.
- **No stale cache:** fact answers are recomputed on every use, so nothing derived from an old fact is reused.

## Rechecking saved gaps

After a profile save or answer patch, active missing-information reviews whose
question is catalogued and now answered from current facts are marked outdated,
and their pre-submit deferral is released for normal re-evaluation.

- **Cost:** no model call or charge.
- **Untouched:** history, submitted answers and submission holds.
- **Timing:** the server runs the recheck in the background after the save returns. Saves made during a running recheck coalesce into one more pass.
- **Failures:** they are logged and never fail the save.

## Not included yet

- Paid background rechecks of saved questions. They need an agreed budget and
  billing rules.
- Option meanings beyond Yes/No, and threshold questions.
- Date-picker and rich-text adapters and the accessibility cross-check.
- A review queue or sampling check for catalog entries after they are verified,
  and a way to retire a wrong entry.
