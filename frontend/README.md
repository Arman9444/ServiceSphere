# ServiceSphere — web frontend

*Find Services. Book Smarter. Experience Intelligence.*

Next.js (App Router, React 19, TypeScript strict) client for the ServiceSphere Go API.
Every screen reads the real API — there is no mock data. When an endpoint is not
mounted on the server you are pointed at, the screen says so ("This feature is not
available on this server yet") instead of inventing numbers.

## Quick start

```bash
cp .env.example .env.local        # API_ORIGIN=http://localhost:8080
npm install
npm run dev                       # http://localhost:3000
```

The Go API must be running at `API_ORIGIN`. With the seeded dev database you can
sign in as `ayesha@demo.servicesphere.local` (customer),
`techmedic@demo.servicesphere.local` / `coolbreeze@demo.servicesphere.local`
(providers) or `admin@demo.servicesphere.local` (admin). The demo password is in the
backend's seed documentation; it is not stored in the frontend. When the API's
`/meta` reports `environment: "development"`, the login page lists the demo accounts
and fills the **email only**.

| Script | What it does |
| --- | --- |
| `npm run dev` | Dev server (Turbopack) |
| `npm run build` | Production build (`output: "standalone"`), then copies `.next/static` + `public/` into `.next/standalone` |
| `npm start` | `node .next/standalone/server.js` (honours `PORT`, `HOSTNAME`) |
| `npm run lint` | ESLint (next core-web-vitals + TS) |
| `npm run typecheck` | `tsc --noEmit` |
| `npm test` | Vitest (jsdom) |
| `npm run test:e2e` | Playwright browser E2E + axe accessibility suite against the real API (see [Tests](#tests)) |

## Environment

| Variable | When | Purpose |
| --- | --- | --- |
| `API_ORIGIN` | build **and** run | Go API origin. The `/api/*` and `/uploads/*` rewrites are compiled at build time; server components and the SSE route handlers read it per request. Use the same value for both. |
| `NEXT_PUBLIC_APP_NAME` | build | Display name in titles (default `ServiceSphere`). |

No API keys or secrets live in the frontend. AI providers are configured on the API.

## How it talks to the API

- **Same origin.** The browser only calls this Next server. `next.config.ts` rewrites
  `/api/:path*` and `/uploads/:path*` to `API_ORIGIN` (registered as `fallback`
  rewrites so app routes win). Auth cookies (`ss_access`, `ss_refresh`, HttpOnly) stay
  first-party and the double-submit cookie `ss_csrf` is readable by our JS.
- **SSE route handlers.** Next's response compression would buffer a rewritten
  `text/event-stream`. The two streaming endpoints therefore have route handlers that
  pipe the upstream body with `Cache-Control: no-cache, no-transform`:
  `src/app/api/v1/me/notifications/stream/route.ts` and
  `src/app/api/v1/assistant/conversations/[id]/messages/route.ts`
  (shared code: `src/lib/api/stream-proxy.ts`). If you put a reverse proxy in front,
  disable buffering for these two paths too (`X-Accel-Buffering: no` is sent).
- **One typed client** — `src/lib/api/client.ts`:
  unwraps the `{data, meta}` / `{error}` envelope into `ApiError`
  (`status`, `code`, `fields`, `requestId`); sends `X-CSRF-Token` from `ss_csrf` on
  every non-GET (fetching `/auth/csrf` first if the cookie is missing); on a 401 it
  calls `/auth/refresh` once (shared promise for concurrent requests) and retries;
  plain-text `404 page not found` from the router becomes `code: "not_implemented"`,
  which screens render as `FeatureUnavailable`. `Idempotency-Key` is sent for booking
  creation and payments (a key is reused while the same request is retried).
- **Forms** — `src/lib/api/forms.ts` maps `error.fields` onto react-hook-form.
- **Server components** — `src/lib/api/server.ts` (`serverApi`) for public, cacheable
  reads (landing, service and provider pages; `revalidate` 60s). It never throws.
- **Role protection** happens twice: `src/proxy.ts` (Next 16 "proxy", formerly
  middleware) decodes the role claim of `ss_access` without trusting it for data and
  redirects wrong roles / signed-out users; the area layouts (`AppShell`) gate again
  on `/auth/me`. The API is still the authority on every request.

## Conventions

- **Money** is integer poisha → `formatMoney(150000)` → `৳1,500`
  (`src/lib/format.ts`). Never floats.
- **Time** is shown in the provider's time zone with a label such as
  "Dhaka time (GMT+6)" (`formatTime`, `tzLabel`).
- **Actions** come from the server: booking buttons render only for
  `allowed_actions`; the server re-validates everything. The cancellation refund
  preview in the cancel dialog is computed client-side from the published policy and
  is labelled as an estimate.
- **AI honesty.** `EngineBadge` shows "AI" (language model) or "Smart rules"
  (deterministic fallback) from the API's `engine` field. Forecasts are dashed with an
  uncertainty band, a legend and the backtest error; AI drafts are editable and
  marked as drafts; assistant actions need an explicit confirmation card.
- **Rendering.** `cacheComponents` is off on purpose: almost every screen is per-user
  and fetched with React Query on the client.

## Structure

```
src/
  app/
    (site)/        public: landing, /services, /services/[slug](/book), /providers/[slug],
                   /compare, /help, /pay/sandbox/[session]
    (auth)/        /login /register /forgot-password /reset-password /verify-email
    (account)/     customer: /dashboard /bookings(/[id]) /assistant /favorites /support(/[id])
                   all roles: /notifications /settings
    provider/      provider console
    admin/         admin console
    api/v1/...     SSE pass-through route handlers (see above)
  components/
    ui/            design system: Button, Field/Input/Select/Switch, Badge, Card/Panel/Stat,
                   States (Skeleton, EmptyState, FeatureUnavailable, ErrorState), Dialog,
                   Toast, Misc (Segmented, Tabs, Pagination, Stars, Avatar…), OrbitLoader
    brand/         Logo, OrbitSphere (hero animation)
    ai/            EngineBadge, DraftNotice, AdvisoryNotice, PredictedLegend
    charts/        TimeSeries, DualSeries, Forecast, BarList, MiniBars (each with a table view)
    booking/       Status, Timeline, SlotPicker, BookingActions, BookingRow
    catalog/ discovery/ landing/ auth/ customer/ assistant/ provider/ admin/ layout/
  lib/
    api/           client, types, forms, server, stream-proxy
    auth/          access rules + session hooks
    format.ts      money / number / date-time helpers
    notifications.ts  SSE hook with backoff
  proxy.ts         role-based redirects
```

## Design tokens

Defined once in `src/app/globals.css` (`@theme`, Tailwind v4):

| Token | Value | Use |
| --- | --- | --- |
| `ink` | `#0E1116` | text, dark surfaces |
| `paper` / `paper-2` | `#F4F1EA` / `#EAE5DA` | page / raised surfaces |
| `jade` / `jade-soft` | `#1F6F5B` / `#D6E7DF` | primary, success |
| `tangerine` | `#FF6B35` | signal accent and focus ring — used sparingly |
| `ochre` | `#C99A2E` | warnings, ratings |
| `brick` | `#B23A2B` | errors, destructive |
| `line` | `#D9D3C6` | hairlines |

Fonts (next/font): Instrument Serif (display), Geist (UI), JetBrains Mono (numbers,
references), Hind Siliguri (Bangla). Motion respects `prefers-reduced-motion`.
Charts use jade `#1E8467` and tangerine `#E8592A`; the second series is always
dashed and every chart has a legend and a table toggle.

## Page → API map

| Page | Endpoints |
| --- | --- |
| `/` | `GET /categories`, `/services?sort=popular`, `/providers`, `/meta` |
| `/services` | `GET /services` (search + `understood`), `/search/suggest`, `/categories`, `/recommendations`, `/me/search-history`, `POST /recommendations/events` |
| `/services/[slug]` | `GET /services/{slug}`, `/services/{id}/reviews`, `/providers/{id}/review-insights`, `/services/{id}/next-available`, favourites |
| `/services/[slug]/book` | `GET /services/{id}/next-available`, `POST /bookings` (Idempotency-Key), `POST /bookings/{id}/payments` |
| `/providers/[slug]` | `GET /providers/{slug}`, `/providers/{id}/availability`, `/providers/{id}/reviews`, review insights |
| `/compare` | `GET /providers/compare` |
| `/help` | `POST /knowledge/ask` |
| `/pay/sandbox/[session]` | `GET /payments/sandbox/sessions/{id}`, `POST …/complete`, `GET /payments/{id}` |
| auth pages | `POST /auth/login|register|forgot-password|reset-password|verify-email|resend-verification`, `GET /auth/me` |
| `/dashboard` | `GET /me/dashboard` (falls back to `/bookings` + `/payments` if absent) |
| `/bookings`, `/bookings/[id]` | `GET /bookings`, `/bookings/{id}`, `/history`, `/invoice`; `POST …/status`, `…/cancel`, `…/reschedule`, `…/payments`, `…/review`, `…/dispute` |
| `/assistant` | `GET/POST/DELETE /assistant/conversations`, `POST …/{id}/messages` (SSE), `POST /assistant/actions/{id}/confirm|cancel` |
| `/favorites` | `GET /me/favorites`, `PUT/DELETE /me/favorites/{services|providers}/{id}` |
| `/support`, `/support/[id]` | `GET/POST /support/tickets`, `POST …/{id}/messages` |
| `/notifications` | `GET /me/notifications`, `POST …/{id}/read`, `…/read-all`, SSE `/me/notifications/stream` |
| `/settings` | `GET/PATCH /me/profile`, `POST /auth/change-password`, `GET/DELETE /auth/sessions`, `POST /auth/logout-all`, `POST /me/delete-account` |
| `/provider` | `GET /provider/dashboard`, `/bookings`, `/provider/earnings`, `/provider/profile` |
| `/provider/bookings(/[id])` | `GET /bookings`, `/bookings/{id}`, `/history`; `POST …/status`; `POST /disputes/{id}/response` |
| `/provider/services(/new, /[id])` | `GET/POST/PATCH/DELETE /provider/services`, image upload/delete, `POST /provider/ai/service-description` |
| `/provider/availability` | `GET/PUT /provider/availability`, `POST/DELETE …/exceptions` |
| `/provider/analytics` | `GET /provider/analytics`, `/provider/insights`, `POST /provider/insights/ask` |
| `/provider/earnings` | `GET /provider/earnings` |
| `/provider/reviews` | `GET /provider/reviews`, `POST /reviews/{id}/response`, review insights |
| `/provider/profile`, `/provider/verification` | `GET/PATCH /provider/profile`, `GET /provider/verification`, upload |
| `/admin` | `GET /admin/dashboard`, `/admin/forecast` |
| `/admin/users` | `GET /admin/users(/{id})`, `PATCH …/status` |
| `/admin/verifications` | `GET /admin/verifications`, `POST /admin/providers/{id}/verification` |
| `/admin/services` | `GET /admin/services`, `PATCH …/moderation`, categories CRUD |
| `/admin/bookings(/[id])` | `GET /admin/bookings`, `/bookings/{id}`, history, invoice |
| `/admin/payments` | `GET /admin/payments`, `/admin/refunds`, `POST /admin/refunds/{id}/decision` |
| `/admin/reviews` | `GET /admin/reviews`, `PATCH …/moderation` |
| `/admin/disputes(/[id])` | `GET /admin/disputes(/{id})`, `POST …/review`, `…/resolution` |
| `/admin/tickets(/[id])` | `GET /admin/tickets(/{id})`, `PATCH`, `POST …/messages`, `…/suggest-reply` |
| `/admin/fraud` | `GET /admin/fraud/flags`, `PATCH …/{id}`, `POST /admin/fraud/scan` |
| `/admin/ai` | `GET /admin/ai/overview`, `GET/PUT /admin/ai/settings`, `GET/POST /admin/ai/eval` |
| `/admin/knowledge` | `GET/POST/PUT/DELETE /admin/knowledge/documents`, reindex, search |
| `/admin/system` | `GET /admin/system`, `/admin/jobs` (+ retry), `/admin/audit-logs`, announcements CRUD |

## Docker

```bash
docker build -t servicesphere-web --build-arg API_ORIGIN=http://api:8080 .
docker run -p 3000:3000 -e API_ORIGIN=http://api:8080 servicesphere-web
```

Multi-stage (`deps` → `build` → `runner`), standalone output, runs as the non-root
`nextjs` user on port 3000.

## Tests

`npm test` runs Vitest: the API client (CSRF header, refresh-once on 401, envelope and
error mapping, idempotency key), form error mapping, money/time formatting, the
search "understood" chips, and the `BookingActions` component.

### Browser end-to-end + accessibility (`e2e/`, Playwright)

Runs in Chromium against the **real** Go API and seeded demo database — no API mocking.

```bash
npx playwright install chromium                    # once
API_ORIGIN=http://localhost:8080 npm run build     # the /api rewrites are compiled at build time
npm run test:e2e                                   # starts the standalone build on :3100
```

- `playwright.config.ts`: projects `desktop-chromium` and `mobile-360` (360×740, touch), plus a
  `setup` project that signs the demo customer/provider/admin in once through the API and stores
  their cookies in `e2e/.auth/` (git-ignored). The web server is `npm run start` on port 3100 with
  `API_ORIGIN` (default `http://localhost:8080`); an already running server on 3100 is reused.
  Set `E2E_BASE_URL` to test another deployment instead (no server is started), `E2E_WORKERS` to
  change parallelism (default 3).
- Specs: public pages and search, help answers with citations, auth and role redirects, a real
  booking (created, seen as pending, then cancelled again), the streaming assistant (its
  conversation is deleted afterwards; proposed actions are never confirmed), provider dashboard and
  analytics, admin pages, axe-core on the main screens (fails on serious/critical issues),
  no horizontal overflow, `prefers-reduced-motion`, and security headers.
- Every test fails on a Content-Security-Policy violation (`e2e/fixtures.ts`).
- The tests sign in with the seeded demo password (`e2e/support.ts`, override with
  `E2E_DEMO_PASSWORD`); it only exists in the local demo database. The wrong-password
  test signs in successfully right afterwards so the account's failed-login counter is reset.

## Security headers

`next.config.ts` → `headers()` sends on every route: a Content-Security-Policy
(`default-src 'self'`; scripts and styles `'self' 'unsafe-inline'` — Next's inline bootstrap
scripts and React style attributes; `'unsafe-eval'` only under `next dev`; images `'self' data: blob:`;
fonts `'self' data:`; `connect-src 'self'`; `frame-ancestors 'none'`; `base-uri`/`form-action 'self'`;
`object-src 'none'`), `X-Content-Type-Options: nosniff`, `Referrer-Policy:
strict-origin-when-cross-origin`, `X-Frame-Options: DENY` and a restrictive `Permissions-Policy`.
Responses proxied from the API (`/api/*`, `/uploads/*`) keep the API's own, stricter headers.
Zod runs jitless (`src/lib/zod.ts` — import `z` from there) so it never tries `new Function`
under this policy.
