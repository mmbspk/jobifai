# Story #182 acceptance record

Role-specific resume and cover generation follows merged PR #183 / story #181.

## Behavior

- Empty role document slots offer Generate beside Upload using the existing Settings controls. Roles are persisted before navigation; unrelated preference edits remain an account-scoped session draft and survive return.
- The correct Generate tab opens with an identified destination role, Back to Preferences, expanded More Options and the full editable instruction preset. The textarea grows with content and width, supports manual resizing, and preserves edited/removed instructions through refresh and back/forward navigation.
- Role flows are isolated from ordinary Generate drafts, uploaded files, job inputs, outputs and requests. Each generation captures its own user, role, kind, instructions and billing key. Account changes cancel in-flight work and clear role state from memory.
- The dedicated role request requires confirmed profile facts and real AI rewriting/writing. Failure never falls back to a render-only resume. Reusable covers pass the existing safeguards; the confirmed profile remains unchanged.
- The exact response version is attached through a conditional server update. Independent slots, global defaults, membership caps, saved policies and approved application versions retain #181 semantics.
- A changed/deleted role preserves generated content and preview, with explicit recovery through Preferences/Documents. Temporary attachment failures retry only attachment. Lost responses reuse the same request key/version; failed first PDF renders retry saved content/provenance without another AI call.
- Preview-render recovery names the known saved version explicitly. Missing or mismatched request mappings fail before AI work, including restoration after refresh.
- Successful attachment refreshes Preferences, Documents and credits, keeps PDF preview, and links back to the highlighted originating role. Known model/render prices provide estimates; unknown pricing is not represented as free AI work.

## Verification

- Race-enabled Go regressions cover exact edited/empty instructions, actual rewriting, exact saved IDs and PDF bytes, independent/idempotent attachment, unchanged confirmed profile/global defaults, malformed keys, missing/deleted roles, concurrent request claims, newer choices, ownership and first-render recovery without another AI call.
- Frontend regressions cover isolated and overlapping role/kind requests, cancellation/account change, edited/removed instructions and Generic market restoration, retained retry billing keys, attachment-only recovery, missing response IDs, exact saved-version preview and preservation of ordinary drafts.
- Browser tests use deterministic model-response fixtures with real server document storage, PDF rendering, role updates and downloads. They cover both kinds, new-role persistence, edited instructions/refresh, exact attachment, preservation of unsaved preferences, return-to-role controls, conflict recovery and responsive layouts. Backend tests independently verify AI rewriting requests.
- Desktop and 390px mobile screenshots were reviewed with the existing Settings/Generate theme, aligned document rows, wrapping controls and a growing instruction field. The reference direction was constrained to the existing app system; no app-wide visual redesign is included.

API contracts: `docs/api.md` and `api/openapi.yaml`. Migration 068 persists generation request/version identity and concurrent request leases, scoped to the authenticated user.
