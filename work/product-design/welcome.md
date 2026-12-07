# Approved welcome implementation

The welcome at `/` and `/welcome` ports the approved product prototype into
React. It preserves the original Jobifai identity, multicolour hero, legible trial
action, six balanced onboarding steps, pricing, features, FAQ and dashboard demo.

Pricing comes from `usePublicPlans`; public pricing cards share `formatPlanPrice`.
Plan credits, duration and Target Role allowances follow the server response.
Unconfigured paid prices say “Price at checkout”.

`Landing.css` is scoped to `.welcome-page`, and the approved palette lives in
`styles/product-tokens.css`. The page does not write the user's theme preference.
Inter is self-hosted with its OFL license. The sandboxed first-party demo lives in
`public/product-preview`; it uses illustrative in-memory data and no application
API calls. It is not a replacement for production dashboard features.

## Checks

- Production build and ESLint pass.
- 451 frontend tests pass.
- 10 welcome/auth browser tests pass against an isolated Go server and database.
- Full desktop and mobile screenshots reviewed; widths 1280, 390 and 320 tested.
- Live pricing/allowances, FAQ keyboard state, CTA contrast, reduced motion,
  responsive sizing, signup links and theme isolation are covered.

The authenticated redesign follows separately. The existing log store attempts
an unauthenticated WebSocket connection when imported on public pages; that
pre-existing behaviour is recorded for the app pass rather than changing auth
and log lifecycle in the welcome PR.
