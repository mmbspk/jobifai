# Answer knowledge: shared question meanings and private facts

This runbook describes how application questions are answered from supplied
information without repeating a model call for every wording or every user.
It is independent of any job site: LinkedIn, SEEK and future sites all use it
through the shared step interpreter.

## Parts

| Part | Package | Shared? | Contents |
| --- | --- | --- | --- |
| Neutral contracts and renderer | `internal/answerkit` | Code only | Typed values (Unknown preserved), requirements (concept + qualifiers + scope), control specs, `Render` |
| Private fact view | `internal/facts` | No, owned per user | Rebuildable projection of profile, preferences and confirmed answers; relationships; answer dependencies; FTS5 evidence search |
| Question catalog | `internal/questions` | Yes | Sanitized question wording, normalized option labels and their meanings, verified requirement. Never answers, facts, permissions, employer/job scope or browser identifiers |
| Adapter | `internal/bot/knowledge.go` | Code only | Converts a captured field to the neutral contracts and back |

## Answering a question

1. The interpreter tries deterministic profile bindings first, unchanged.
2. The knowledge pass looks up the question shape in the catalog. A hit is bound
   to this application's context (`@job.country` resolves from the vacancy, and
   an unresolved placeholder fails closed).
3. Owned facts for that concept are rendered into the current control. Only one
   distinct supported rendering is used. Unknown values, conflicts, expired or
   withdrawn facts, unmatched qualifiers, conditions or scope, and any current
   option without a catalogued meaning leave the field to the existing path.
4. Used facts are pinned as dependencies. Source fact answers (`SourceFact`) are
   never written to the mapping cache.
5. Misses continue through mapping lookup and the existing model path.

## Learning

The proposal prompt may state a `requirement` from the reviewed concept list.
The independent verifier must return `requirement_matches: true`, and the answer
itself must be verified, before the meaning is shared. Learning is limited to
non-threshold factual questions, and to choice sets whose meaning is locally
certain (Yes/No). Wording with contact details, links, long digit runs or the
user's own name, contact or employer details stays private. Employer and job
scope is stripped. A different verified interpretation of the same shape marks
it `disputed`, and nobody reuses it until reviewed.

## Freshness

Saving a profile, preferences or a confirmation marks the projection dirty in
the same transaction. A dirty projection blocks reuse until a deterministic
refresh, which runs on demand with no model call. After a refresh only changed
or withdrawn facts invalidate a dependent answer; rebuilding indexes alone does
not. A skill listed in a role is linked to that role but never treated as
experience for the whole period. Supported periods count overlap once and never
invent precision.

## Not included yet

- Paid background rechecks of saved questions. They need an agreed budget and
  billing rules.
- Option meanings beyond Yes/No, and threshold questions.
- Date-picker and rich-text adapters and the accessibility cross-check.
