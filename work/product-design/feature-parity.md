# Product design rollout and feature parity

Audited against main at c539996, the route tree, page components, API clients and
existing frontend/e2e tests on 2026-12-07. The approved colourful dashboard is
the design reference. The welcome is merged in PR #185; this app PR targets main.

## What this first app pass changes

Shared light palette, typography, surfaces, controls, navigation and dashboard
composition now follow the approved system. Dark mode and saved theme choice
remain supported. Existing settings, job, document, Generate and admin pages
inherit the shared foundation; their detailed workflows are preserved.

The production dashboard uses real data and retains readiness/credit gates,
all bot states, controls, counts, matches, documents and logs. Logs has one
responsive instance, with search, safe highlighting, auto-scroll, current role,
connection state, clear and historical-run state. Ctrl/Cmd+F is local to the
focused Logs panel. Auto-scroll moves the panel, not the entire page. Public
imports no longer open an unauthenticated log socket.

This is the first app implementation pass, not a claim that every nested form,
dialog, external platform flow and backend outcome has been redesigned or
exhaustively qualified. Deeper changes must follow the inventory below.

## Inventory: retain these capabilities when changing a screen

| Area / routes | Controls and details that must remain | Existing regression coverage |
| --- | --- | --- |
| Welcome, pricing | Live prices/currency/interval, credits, trial days, Target Role limits, credit explanation, Halal filter, workflow, FAQ, signup/login, labelled demo | welcome, auth |
| Login, registration, password recovery, email verification/change | Password and Google auth, validation/errors, expiry, resend, destination restoration, stored-session handling | auth; account/auth unit tests |
| Global shell | All jobs lists, Documents, Generate, Review visibility, Settings, admin guard, credits, collapse persistence, mobile navigation, themes, sign-out, verification and answer notices | navigation, manual-review, admin; sidebar/bottom-nav unit tests |
| Home / dashboard | Setup readiness and refresh/dismiss, platform choice, start/pause/resume/stop, running/paused/stopped/error/review/user-action states, current job, daily limit/progress, quota gates, four metrics, matches, documents, Logs | dashboard, setup-guide, resource-metering; BotStatusCard/useBot/useLogs |
| Review | Approve/skip, correct queue-vs-submitted distinction, match reasoning, scores, ethics verdict, job links, regional documents, preview/download, document failures/retry, disabled review mode | manual-review, jobs-populated; review document tests |
| Applied | Platform/today filters, pagination, application details, scores when available, profile/job links, document access, deletion | jobs, jobs-populated |
| Skipped | Platform/reason/today filters, pagination, reasons and delete controls | jobs, jobs-populated |
| Cannot Apply | Failure/manual-step explanation, retry one/all, requeue, manual mark-applied, platform filtering and confirmation/error states | jobs-populated; JobsCannotApply/API tests |
| Top Matches | Matching/ethics reasoning, filtering/sorting/pagination, application/job links, mark applied, dismiss, company blacklist, document preparation | jobs-populated; TopMatches/score visibility tests |
| Documents | Original uploads, resume/letter versions, create/edit, defaults, regional market/style, manual and AI actions, previews/downloads, quota gates, deletion confirmation | documents; Documents/ResumeVersionEditor consumers |
| Generate | URL or description input, job fit, resume, letter, application answers, context, regenerate/copy/download/PDF, regional choices, progress/errors and quota handling | generate; Generate/generationStore tests |
| Target Role generation | Role-specific resume/letter instructions, persisted drafts, PDF preview/download, exact-version attachment, newer-selection conflict recovery and unsaved Preferences edits | role-generation; GenerateRole/roleGenerationStore/resumeRole tests |
| Settings → Account | Display name, email change and verification, Google/password account distinctions, deletion confirmations | Account tests |
| Settings → Application | Daily limit, review toggle, score threshold, max jobs per keyword, optional Halal filter, resume/letter policies, market/style/tone, attachment fallback options | settings, manual-review, target-roles |
| Application answers | Common facts, sources/evidence, topic catalog, privacy/sensitive facts, explicit confirmation, unread vs unresolved, load more, stale revisions and conflict recovery | application-answers, application-answers-import; related unit tests |
| Answer meaning and mappings | Original select/radio/checkbox/text controls and constraints, meaning vs original answer, question/employer/equivalent reuse scope, consent methods, edit/revoke, legacy answers, confirm/dismiss, question mappings | confirmed-answer-meaning; OriginalAnswerControl/AnswerMeaningControl/FormMappingReview tests |
| Settings → Preferences | Target Roles and membership limits, per-role document defaults, saved/unsaved role state, search locations/radius, experience, job type, listing age, blacklists | target-roles; TargetRoleList/preferences tests |
| Settings → Profile | Resume upload/extraction, profile view switching, personal/contact/address/links, summary, skills, education, experience, projects, certifications, publications, presentations, grants, languages, interests/instructions, answer import/provenance | application-answers-import; Resume tests |
| Settings → Platforms | LinkedIn and SEEK credentials/session status, connect/reconnect, remote browser, personal AI provider/model/key where available | settings, setup-guide; API tests |
| Settings → Plan / Usage | Trial/paid/unlimited/blocked/expired states, balance/allowance/top-ups, checkout and portal, billing return sync, AI/browser/PDF usage and period boundaries | resource-metering; Usage/quota tests |
| Settings → Security | Existing password/Google account distinctions, password change, validation and failure states | Security tests |
| Admin → Overview / Users | Metrics, user search/details, administrator/tester/verbose-log flags, credit enforcement/overrides, model/API-key overrides | admin; Overview tests |
| Admin → Provider / Models | Provider/proxy/key/connection checks, task overrides, effective policies, evaluations, recommendations, apply/rollback and policy audit | admin; provider/defaults tests |
| Admin → AI usage / Resource usage / Economics | Date/user/model/task filters, pagination, call detail, latency/errors, raw/loaded costs, tokens/credits, browser duration and PDF events | resource-metering; usage/economics/resource tests |
| Admin → Quota | Plans/trial/top-up config, Stripe price references, credit formula and grace, billing operations/webhooks/reconciliation, browser/PDF metering | admin, resource-metering |
| Admin → Defaults / Automation / Retention / Audit | SMTP/test email/public URL, browser and human-behaviour defaults, reader/apply-engine controls, submitted-document retention, policy audit, job/scoring/error inspection | admin, job-page-reading; JobPageSettings/ApplyEngineSettings tests |
| Aliases and access controls | Legacy settings/admin redirects, protected-page login return, non-admin rejection, disabled review redirect | auth, manual-review; routing tests |

## Concurrent feature work

PR #184's Target Role generation, preview/recovery and automatic attachment are
now included from main. This pass retains its forms, stores and generation
components; its unit and e2e tests are part of the integrated validation below.
PR #172's automation recovery work also remains separate; bot state handlers
and API contracts are retained here.

## How new features fit

- Use semantic theme tokens instead of literal colours in app screens. The
  primitive palette is in product-tokens.css, theme mappings and common layout
  rules in app-design.css. Tokens apply at the document so Radix portals match.
- Use FeaturePanel, Button, PageHeader and existing input/dialog primitives.
  A feature chooses sky, peach, mint, lavender or rose through data-tone.
  Semantic success/warning/error colours remain separate from feature identity.
- featureToneForPath supplies a safe lavender default. Adding a route does not
  depend on adding a colour mapping, and no feature permissions live in it.
- Keep server hooks, mutations, query keys, validation and form state in their
  current owners. Layout components only arrange and present them.
- Do not hide controls to fit the design. Long content wraps or uses an explicitly
  scrollable table/panel. Loading, empty, error, disabled and populated states
  need the same attention as the normal state.
- The route-audit test fails if a canonical route is added without being included
  in design coverage. Add its path and identifying heading; retain existing
  workflow tests rather than replacing them with screenshots.
- Validate light/dark, desktop/mobile, reduced motion and keyboard behaviour.
  Capture screenshots with JOBIFAI_DESIGN_SCREENSHOTS=1 when layout changes.

## Next screen-level passes

1. Review and job lists: align expanded details and application/document actions.
2. Documents and Generate: align editors, long-running progress and preview panels.
3. Profile, Preferences and application answers: align dense forms without dropping
   fields, provenance, scopes or original question constraints. Ask Juice for a
   referenced anchor only if the existing system cannot answer these layouts.
4. Billing/platform/account and admin tools: finish detailed responsive and state
   reviews, especially external authentication, payments and large data tables.

Each pass needs its applicable workflow tests and screenshots before merge.
Shared components and tests reduce regression risk; they cannot guarantee that
future changes will never regress.

## Validation of this first pass

- Production build, TypeScript and ESLint pass. Vite retains the existing large
  bundle advisory; this change does not introduce a code-splitting migration.
- The full frontend suite passed with V8 coverage, matching CI: 478 tests in
  59 files, including Profile rebase and Target Role generation regressions.
- The full integrated Playwright suite passed: 112 tests against a rebuilt Go
  server and a fresh temporary database. This includes dashboard keyboard/Logs
  checks, the public-page sweep and the Target Role generation, exact-version
  attachment and conflict-recovery flows.
- The route sweep covers 28 authenticated routes and nine public paths at 1280px
  and 390px in both themes. It checks loaded headings, browser errors on app
  routes and horizontal overflow. Dashboard checks also cover 320px and ensure
  a single Logs panel survives viewport changes.
- Full-page captures were reviewed for app routes, with focused checks of the
  loaded Profile and member Plan screens, public pricing/authentication screens
  and mobile/dark layouts, plus the integrated Target Role screens. The corrected
  welcome preview was also checked in the browser: Logs stays beside search and
  documents remain inside the embed.

These checks exercise the existing local feature flows and layout. Live payment
checkout, third-party authentication and real job-board submissions were not
performed. The backend is unchanged.
