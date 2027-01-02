# Alt Frontend SV

_Last reviewed: September 5, 2026 (routes and screens: January 2, 2027)_

**Location:** `alt-frontend-sv`
**Base Path:** `/` (root). `vite.config.ts` sets `kit.paths.base = ""` via `sveltekit({ paths: { base: "" } })`. The app previously ran under `/sv`; that prefix now survives only as a small set of server-side redirect stubs (`/sv`, `/sv/home` → `/feeds`; `/sv/error`, `/sv/register`, `/sv/auth/login` → the equivalent root path) kept for old bookmarks and Kratos return URLs.

## Role
- **Next-Gen Frontend**: A SvelteKit (Svelte 5 Runes) + Vite application serving as the modern, high-performance interface for the platform.
- **Unified Interface**: One set of screens for phones, tablets and desktops. Most screens are one component whose layout changes at 48rem and 64rem.
- **Auth Consumer**: Integrated with Ory Kratos for identity management, using `auth-hub` for backend token exchange.

## Architecture Snapshot

| Layer | Details |
| --- | --- |
| **Routing** | File-system based routing in `src/routes`. Served at the **root (`/`)** base path (configured in `vite.config.ts`). |
| **State Management** | **Svelte 5 Runes** (`$state`, `$derived`, `$effect`) for reactive state. `src/lib/stores` contains global stores (e.g., `auth.svelte.ts`). |
| **Data Fetching** | `src/lib/api.ts` wraps `fetch` for REST. `src/lib/connect/` handles Connect-RPC. Server-side calls (`transport-server.ts`, `backend-rest-client.ts`) target `BACKEND_CONNECT_URL` / `BACKEND_REST_URL`, which in the Compose deployment (`compose/core.yaml`) default to `alt-butterfly-facade:9250` — i.e. through the BFF, not straight to alt-backend. Token exchange with `auth-hub` provides `X-Alt-Backend-Token` (JWT). |
| **Real-time** | Connect-RPC server streaming via `src/lib/connect/streamingAdapter.ts` is now the typed stream path and has replaced the REST SSE fallback for feed stats (`useFeedStats.svelte.ts` delegates to `useStreamingFeedStats.svelte.ts`). Raw SSE parsing helpers remain at `src/lib/utils/sse-parser.ts` / `sse-processors.ts`; the only remaining `EventSource` consumer is `SystemMonitorTab.svelte` on `/eval-dashboard`. |
| **Styling** | **TailwindCSS v4** (using the new Vite plugin) with `bits-ui` for primitives and `@lucide/svelte` for icons. |
| **Middleware** | `src/hooks.server.ts` validates Ory sessions, populates `event.locals.User` / `Session`, and handles redirects for protected routes. |

### Data Path Overview

The browser's application data path (REST + Connect-RPC through this SvelteKit server's `/api/*` routes) is same-origin; the server then calls out server-side, and in the Compose stack (`compose/core.yaml`) that hop goes to `alt-butterfly-facade` (the BFF) on `:9250`, which forwards to alt-backend. Two edge routes are a deliberate exception: Plecto sends them browser-direct to alt-backend, bypassing both this server and the BFF — the signed `/v1/images/proxy/*` OG-image proxy (live, rendered as an `<img src>` in `VisualPreviewCard.svelte`) and the now-vestigial `/api/v1/sse/*` REST SSE fallback (`useFeedStats.svelte.ts` records that this path and alt-backend's `/v1/sse/feeds/stats` were retired in favor of Connect-RPC streaming). See `plecto/manifest.toml` routes 1 and 5. A leaner dev-only stack (`compose/dev.yaml`, no BFF container) only repoints `BACKEND_CONNECT_URL` at `alt-backend:9101`; it never sets `BACKEND_REST_URL`, so the REST client still resolves to its code default of `alt-butterfly-facade:9250` — a host that stack does not define (`dev.yaml` sets the dead `BACKEND_BASE_URL` instead, which nothing in `src/` reads).

| Protocol | Server-side target (prod default) | Use Case |
|----------|------------------------------------|----------|
| **REST** | `alt-butterfly-facade:9250` (BFF) | Legacy endpoints, SSE streams |
| **Connect-RPC** | `alt-butterfly-facade:9250` (BFF) | Typed RPC, streaming procedures |

```mermaid
flowchart TD
    Browser["Browser"]:::browser -->|"/*"| Frontend["alt-frontend-sv<br/>SvelteKit :4173"]:::frontend

    subgraph Auth["Authentication"]
        direction LR
        Ory["Ory Kratos<br/>:4433"]:::auth
        AuthHub["auth-hub<br/>:8888"]:::auth
    end

    BFF["alt-butterfly-facade<br/>BFF :9250"]:::bff
    Backend["alt-backend<br/>REST :9000 / Connect :9101"]:::backend

    %% Auth Flow
    Frontend -. "Session Cookie" .-> Ory
    Ory -. "Session Valid" .-> Frontend
    Frontend -- "Exchange Token" --> AuthHub
    AuthHub -- "X-Alt-Backend-Token<br/>(JWT)" --> Frontend

    %% Data Flow (default: server-side hop from Frontend through the BFF)
    Frontend -- "REST + Connect-RPC" --> BFF
    BFF -- "REST + Connect-RPC" --> Backend

    %% Edge exception: Plecto sends this route browser-direct to alt-backend,
    %% bypassing both the SvelteKit server and the BFF
    Browser -. "/v1/images/proxy/*" .-> Backend

    %% Streaming
    Backend -. "SSE / RPC Stream" .-> BFF
    BFF -. "SSE / RPC Stream" .-> Frontend

    %% Styles
    classDef browser fill:#6b7280,stroke:#374151,color:#fff
    classDef frontend fill:#3b82f6,stroke:#1d4ed8,color:#fff
    classDef auth fill:#8b5cf6,stroke:#6d28d9,color:#fff
    classDef bff fill:#f59e0b,stroke:#b45309,color:#fff
    classDef backend fill:#10b981,stroke:#059669,color:#fff
```

## Route Table

The app uses SvelteKit file-system routing at the root base path. The `(app)` route group applies the responsive layout (desktop/mobile detection via `ResponsiveLayout`).

### Page Routes

| Route | Description | Layout Group |
|-------|-------------|--------------|
| `/` | Signed-in readers go to `/today` (303); anyone else gets links to log in or register | root |
| `/today` | Today, the start screen: the reading queue, takeaways to revisit, the recap and updated themes | `(app)` |
| `/home` | Redirects to `/today` ([[001043]]) | `(app)` |
| `/login` | Ory Kratos login flow | root |
| `/auth/login` | Alternative Ory Kratos login flow | root |
| `/register` | Ory Kratos registration flow | root |
| `/error` | Error display page | root |
| `/feeds` | Library: every article by date, with the chosen one beside the list on a desktop | `(app)` |
| `/feeds/search` | Full-text feed search with infinite scroll | `(app)` |
| `/feeds/favorites` | Favorites: articles the reader kept | `(app)` |
| `/feeds/viewed` | Viewed: articles the reader has read | `(app)` |
| `/feeds/swipe` | Redirects to `/feeds/swipe/visual-preview` | `(app)` |
| `/feeds/swipe/visual-preview` | Swipe: one card at a time, left to pass and right to read today. On a desktop it points to the Library | `(app)` |
| `/feeds/visual-preview` | Gallery: articles by their cover image | `(app)` |
| `/feeds/tag-trail` | Tag Trail: from one article to others that share its tags | `(app)` |
| `/feeds/tag-verse` | Tag Verse: the tags in 3D, or as a list | `(app)` |
| `/articles/[id]` | Article detail view | `(app)` |
| `/articles/by-tag` | Articles filtered by tag | `(app)` |
| `/settings/feeds` | Feeds: add and remove feeds, OPML, daily caps | `(app)` |
| `/settings/notifications` | Notification preferences | `(app)` |
| `/settings/knowledge-home-admin` | Redirects to `/admin/knowledge-home` | `(app)` |
| `/search` | Global search | `(app)` |
| `/augur` | AI chat interface (Ask Augur) | `(app)` |
| `/augur/[conversationId]` | Single Augur conversation | `(app)` |
| `/augur/history` | History of Augur conversations | `(app)` |
| `/acolyte` | Acolyte report list | `(app)` |
| `/acolyte/new` | Start a new Acolyte report | `(app)` |
| `/acolyte/reports/[id]` | Acolyte report detail | `(app)` |
| `/knowledge` | Themes: pages built from the articles the reader has read | `(app)` |
| `/knowledge/themes/[themeId]` | One theme: key points with their sources, and the reader's questions and notes | `(app)` |
| `/knowledge/takeaways` | Takeaways: every note the reader has kept | `(app)` |
| `/knowledge/trail` | Redirects to `/knowledge` ([[001043]]) | `(app)` |
| `/recap` | 3-day recap viewer | `(app)` |
| `/recap/cards` | Topic Cards recap viewer (ranked Japanese story cards with sources) | `(app)` |
| `/recap/morning-letter` | Morning letter recap | `(app)` |
| `/recap/job-status` | Recap generation job status | `(app)` |
| `/dashboard` | Daily Pulse: the recap, the latest unread articles and the running counts | `(app)` |
| `/stats` | Statistics: counts and trend charts | `(app)` |
| `/menu` | Menu: the phone's way to every screen the tabs do not hold | `(app)` |
| `/admin/knowledge-home` | Knowledge Home admin dashboard (SLO, Reproject, Backfill, Projection Health) | `(app)` |
| `/admin/monitor` | System monitor (Prometheus-backed, via `AdminMonitorService`) | `(app)` |
| `/eval-dashboard` | `Recap Evaluation`: evaluation metrics dashboard (classification, clustering, summarization) | root |
| `/[...path]` | Catch-all: throws HTTP 404 (`error(404, "Not Found")`) for unknown paths | root |

> **Legacy `/sv/*` redirects**: `/sv`, `/sv/home` (→ `/feeds`) and `/sv/error`, `/sv/register`, `/sv/auth/login` (→ the equivalent root path) are pure server-side redirect stubs (`+page.server.ts`, no UI) kept for old bookmarks and Kratos return URLs from when the app was served under `/sv`. There is no `/sv/desktop/*` or `/sv/mobile/*` — those legacy device-specific route trees have been removed; only the responsive `(app)` layout remains.

### API / Server Routes

| Route | Method | Description |
|-------|--------|-------------|
| `/health` | GET | Health check (returns `OK` plain text) |
| `/logout` | POST | Ory Kratos logout |
| `/api/auth/csrf` | GET | CSRF token for auth flows |
| `/api/v1/feeds/*` | Various | Backend proxy: feed stats, cursor fetch, read status, trends |
| `/api/v1/rss-feed-link/*` | Various | Backend proxy: RSS feed link CRUD (add/remove, OPML import/export) |
| `/api/v1/dashboard/*` | Various | Backend proxy: admin dashboard data (overview, metrics, logs, jobs) |
| `/api/v1/generate/recaps/*` | POST | Backend proxy: trigger recap generation |
| `/api/v1/generate/topic-cards` | POST | Backend proxy: trigger topic-cards generation (via BFF `/v1/dashboard/generate/topic-cards`) |
| `/api/feeds/random` | GET | Random feed selection |
| `/api/feeds/[id]/tags` | Various | Per-feed tag operations |
| `/api/articles/*` | Various | Backend proxy: article tags |
| `/api/admin/knowledge-home` (+ `/sovereign`) | Various | Knowledge Home admin proxy |
| `/api/v2/alt.admin_monitor.v1.AdminMonitorService/[...path]` | Various | Connect-RPC proxy for the admin monitor service |
| `/api/v2/[...path]` | Various | Connect-RPC proxy (passthrough to `BACKEND_CONNECT_URL`, the BFF in production — see allowlist below) |

Most of these server routes call out to `BACKEND_CONNECT_URL` / `BACKEND_REST_URL`, which point at `alt-butterfly-facade:9250` in the Compose deployment (`compose/core.yaml`). `/api/admin/knowledge-home` and `/api/v2/alt.admin_monitor.v1.AdminMonitorService/[...path]` use `BFF_CONNECT_URL` (default `http://alt-butterfly-facade:9250`). The dashboard job routes (`/api/v1/dashboard/job-progress`, `/api/v1/dashboard/job-stats`) and generate routes (`/api/v1/generate/recaps/3days`, `/api/v1/generate/topic-cards`) also route through the BFF to alt-backend's admin `/v1/dashboard/*` surface, which enforces admin role server-side and calls recap-worker over mTLS (`:9443`). Only `/api/admin/knowledge-home/sovereign` still calls `SOVEREIGN_METRICS_URL` (default `http://knowledge-sovereign:9501`) directly. `/api/v2/[...path]` additionally enforces a positive allowlist (`$lib/gen/allowlist`, generated from the `(alt.api.v1.visibility)` proto option) so only public Connect-RPC services are reachable through it.

## Key Directories

- `src/routes`:
    - `(app)/today`: Today, the start screen.
    - `(app)/feeds`: Library, Favorites, Viewed, Swipe, Gallery, Tag Trail and Tag Verse.
    - `(app)/knowledge`: Themes and Takeaways.
    - `(app)/augur`: AI chat interface.
    - `(app)/recap/*`: Recap views (3-day, topic cards, morning letter, job status).
    - `(app)/settings/feeds`: Feed management.
    - `(app)/dashboard`: Daily Pulse, the recap and the latest articles at a glance.
    - `(app)/stats`: Analytics and trend charts.
    - `/login`, `/register`: Authentication pages.
    - `/health`: Health check endpoint.
    - `/api/v2/[...path]`: Connect-RPC proxy endpoint.
    - `/sv/*`: Legacy redirect stubs to the equivalent root-path route (no UI).
- `src/lib`:
    - `api.ts`: REST API client. Handles token exchange and error normalization.
    - `connect/`: Connect-RPC transport and client setup. `transport-server.ts` (server-side) and `backend-rest-client.ts` target `BACKEND_CONNECT_URL` / `BACKEND_REST_URL` — the BFF (`alt-butterfly-facade:9250`) in production.
    - `gen/`: Generated protobuf definitions (feeds, articles, augur, rss, recap, morning_letter, knowledge_home, admin_monitor, etc.).
    - `actions/`: Svelte actions (swipe, infinite-scroll).
    - `schema/`: Validation schemas using Valibot.
    - `ui/`: The shared design parts, their classes, and the test that keeps the screens to them.
    - `components/`: The screens' own components.
    - `stores/`: Global state using Runes (e.g., `auth.svelte.ts`).
    - `hooks/`: Custom Svelte hooks (e.g., `useFeedStats.svelte.ts` / `useStreamingFeedStats.svelte.ts`, `useKnowledgeHome.svelte.ts`, `useKnowledgeHomeAdmin.svelte.ts`).

## Connect-RPC Modules

Located in `src/lib/connect/`:

| Module | Description |
|--------|-------------|
| `feeds.ts` | Feed stats, unread/read/favorite feeds, search, streaming, mark-as-read |
| `articles.ts` | Article operations (fetch, update, favorite, fetchTagCloud) |
| `recap.ts` | Recap generation and retrieval (3-day) |
| `augur.ts` | AI chat streaming interface |
| `rss.ts` | RSS feed management (add, remove, import OPML) |
| `morning_letter.ts` | Morning letter generation and retrieval |
| `knowledge_home_admin.ts` | Knowledge Home Admin API client (projection health, feature flags, backfill, SLO, reproject operations) |
| `reading.ts` | The Read today queue, takeaways, article connections and Themes |
| `tts.ts` | TTSService client (streamed speech) |
| `knowledge_home.ts` | KnowledgeHomeService client. Since `/home` became a redirect ([[001043]]), screens use it only to record that an article was opened |
| `knowledge_trail.ts` | KnowledgeTrailService client. No screen uses it since `/knowledge/trail` became a redirect ([[001043]]) |
| `global_search.ts` | GlobalSearchService client |
| `acolyte.ts` / `acolyteAutostart.ts` | Acolyte report client (REST wrapper over `/api/v2` pending proto codegen) and autostart/resume URL-param resolution |
| `admin_monitor.ts` | AdminMonitorService client (system monitor, Prometheus-backed) |
| `streamingAdapter.ts` | Streaming support utilities for Connect-RPC |

The REST-to-Connect-RPC migration described in earlier revisions of this document is complete: the gradual-migration feature flag system (`src/lib/features/flags.ts`) has been removed from the codebase, and `PUBLIC_USE_CONNECT_FEEDS` / `PUBLIC_USE_CONNECT_ARTICLES` / `PUBLIC_USE_CONNECT_RSS` / `PUBLIC_USE_CONNECT_STREAMING` are no longer read anywhere or declared in `compose/`.

## Components Overview

The look of every screen comes from three places: the tokens in `src/app.css`, the classes in `src/lib/ui/ui.css`, and the parts in `src/lib/ui/`. A screen does not bring its own buttons, rows or colors. What each part is for, and the six rules behind them, are in `alt-frontend-sv/docs/DESIGN_LANGUAGE.md` ([[001285]]).

### Shared design parts (`src/lib/ui/`)
- Headings: `ScreenHeader`, `BackHeader`, `Section`
- Reading matter: `Lead`, `ArticleRow`, `Passage`, `SourceList`, `Cite`
- Controls: `Button`, `Segmented`, `TextField`, `Confirm`
- Answers: `StateBlock` (loading, empty, failed), `Notice` (a part has failed), `Toast` (something that can be undone), `Status`, `Mark`, `Figure`
- `format.ts`: the one way dates, times, counts and languages are written
- `design-rules.test.ts`: fails on a color, size, shadow or corner written into a `.svelte` file. `design-rules.pending/` lists the files that may still break a rule, and only shrinks.

### Screens' own components (`src/lib/components/`)
Most screens are one component for every width, switched at 48rem and 64rem. `desktop/` and `mobile/` keep the names they had and hold the larger parts of a few screens.
- `layout/`: the frame around every screen, the notice for a stack that is not set up, logout
- `desktop/layout/Sidebar.svelte`, `mobile/MobileBottomNav.svelte`, `mobile/MobileMenuPage.svelte`: the three ways around, all named from `src/lib/config/navigation.ts`
- `desktop/feeds/`, `mobile/feeds/`: Library and its panel for the chosen article, Gallery, Swipe
- `search/`, `mobile/tag-trail/`, `desktop/tag-verse/` (Three.js/Threlte v8, loaded only where the 3D view is shown)
- `desktop/recap/`, `mobile/recap/`, `recap/`, `morning-letter/`
- `desktop/augur/`, `theme/`, `acolyte/`
- `desktop/dashboard/` (Daily Pulse), `desktop/stats/`, `recap/job-status/`, `admin/monitor/`, `knowledge-home-admin/`, `dashboard/` (the evaluation dashboard)
- `feeds/`: feed settings
- `ui/`: the `bits-ui` wrappers the parts above build on (dialog, sheet, tooltip and the like)

The article reader is in `src/lib/reader/`, and what the reader has written is shown by `src/lib/reading/TakeawayEntry.svelte`.

No screen renders the files listed in `src/lib/ui/design-rules.pending/unused.txt`.

## XSS Prevention

The frontend implements a **two-layer sanitization strategy** to protect against XSS attacks when rendering RSS feed content:

### Layer 1: Domain-Level Sanitization (`src/lib/domain/feed/sanitize.ts`)

All feed data from the backend is sanitized at the domain boundary before entering the view layer:

- **`sanitizeContent()`**: Strips all HTML tags, collapses whitespace, decodes HTML entities (`&amp;`, `&lt;`, `&#x27;`, etc.), and enforces max-length limits.
- **`sanitizeUrl()`**: Rejects URLs that do not start with `http://` or `https://`, blocking `javascript:`, `data:`, `vbscript:`, and `file:` protocols.
- **`sanitizeFeed()`**: Applies the above to all feed fields (title, description, author, link) before they reach components.

### Layer 2: HTML Sanitization (`src/lib/utils/sanitizeHtml.ts`)

For cases where rich HTML must be rendered via Svelte's `{@html}` directive (e.g., article content detail views), `dompurify` (v3.x) provides defense-in-depth:

- **Allowlist approach**: Only structural tags (`p`, `h1`-`h6`, `ul`, `ol`, `table`, `blockquote`, `pre`, `code`, etc.), text formatting (`strong`, `em`, `mark`), and links (`a`) are permitted. All other tags (including `<script>`, `<iframe>`, `<img>`) are stripped.
- **`<img>` intentionally excluded**: Image tags are blocked because Alt does not fetch images, and `<img>` is a common XSS vector via `onerror`/`onload` event handlers.
- **Attribute allowlist**: Only `href`, `title`, `class`, `target`, and `rel` are allowed. No `src`, `style`, or event-handler attributes pass through.
- **Link hardening**: A DOMPurify `afterSanitizeAttributes` hook forces `target="_blank"` and `rel="noopener noreferrer"` on all `<a>` tags.
- **Protocol restriction**: A custom `ALLOWED_URI_REGEXP` limits `href` values to `http:` and `https:` schemes only.
- **Data attributes disabled**: `ALLOW_DATA_ATTR: false` prevents `data:` URI injection.
- **Browser only**: Sanitizing needs a DOM, which the server does not have. `sanitizeHtml()` and `parseMarkdown()` throw for non-empty input there instead of returning raw HTML ([[001150]]).

**Usage**: The `sanitizeHtml()` function is called in `RenderFeedDetails.svelte` (mobile) before passing article content to `{@html}`. Both layers are covered by unit tests (`sanitize.test.ts`, `sanitizeHtml.test.ts`).

## Design Principles & Invariants

- **One design system**: every screen follows `alt-frontend-sv/docs/DESIGN_LANGUAGE.md`. One main thing per screen, a typeface for each voice, color only where it means something, lines instead of boxes. UI text is written in English ([[001285]]).
- **Flat Text Invariant**: Text elements are treated as flat interface elements; there are no shadows, rounded corners or 3D text styling.
- **Reduced Motion Support**: When `prefers-reduced-motion` is active, depth simulations, parallax effects, and animated blurs are disabled or replaced with dissolve transitions, highlight fades, or color shifts.
- **Acolyte Product Constraints**: No play/regeneration buttons on the report list view (`/acolyte`); generation is triggered only from detailed review contexts. Two-line UI element is maintained as an Acolyte design feature.

## Known failure patterns

- Self-refiring `$effect` fetch loop (30 fetches/s) → `$effect` tracks every reactive read across the whole call stack, so a guard flag read inside a called function re-triggers the effect. Gate with `untrack()` / `$derived` value-equality; write guard conditions directly in the effect condition. → [[000320]] [[000441]] PM-2026-039
- Fetch storm (`ERR_INSUFFICIENT_RESOURCES`, 50+ fetches in one ms) → unconditional `invalidateAll()` from a stream callback forms a positive feedback loop with `$effect` `data` tracking. Standard prescription: debounce (~600ms) + single-flight coalescer + scoped `invalidate(name)`; the backend also needs `singleflight.Group`. → [[000847]] [[000320]] PM-2026-039
- Infinite scroll stalls with `each_key_duplicate` crash → duplicate keys in keyed `{#each}` break Svelte reconcile with no warning; Meilisearch hybrid offset pagination violated the implicit "pages are disjoint" contract. Dedupe app-side (`appendUniqueById`). → [[000228]] PM-2026-044
- "Cannot Open Page" / broken app after deploy → stale HTML references old `_app/immutable/*` chunk hashes (404). The server answers a missing `/_app/immutable/*.js` itself (`src/lib/missing-build-script.ts`): a page that has not started reloads, at most three times, and a running page gets a plain import error, so SvelteKit opens the tapped screen from the new version. `version.pollInterval` only marks the tab as outdated; the move happens on the next screen change (`src/lib/new-build.ts`), never while the reader stays on a screen. Files that buttons import when pressed are loaded in `(app)/+layout.svelte`. The edge 404→200 stub (Plecto `stale-chunk-heal`) stays as the second line, and SSR HTML keeps `Cache-Control: no-cache`. → [[001154]] [[000898]] [[000902]] [[000412]]
- Session ends while a screen stays open → every screen showed its own general error. `watchSession` notices a 401 from `/api/` in one place and `SessionEndedNotice` offers the way to sign in; a 503 is not a signed-out reader. Text being written is kept in `sessionStorage` (`src/lib/stores/draft.svelte.ts`). → [[001154]]
- Streaming UI dead while every request returns 200 (4-week latency) → four independent defects composed: JWT TTL (5m) shorter than stream lifetime, missing dedicated nginx streaming location (buffering; the edge is now Plecto, and each streaming service needs its own explicit `path_prefix` route in `plecto/manifest.toml` — Plecto has no regex catch-all either), reconnect race in catch handlers (check `signal.aborted` even there), and duplicate event firing. SLI on body size / stream count / reconnect interval; pre-flight with [[connect-rpc-streaming-checklist]]. → [[000929]] PM-2026-045
- Previous article's summary shown on the new article → AbortController alone is insufficient for streamed `$state` updates; capture the request-time URL/ID and compare it inside every async callback (stale-response guard). → [[000552]] PM-2026-003
- SSR-wide 429 from auth-hub → fetching `/session` per component tripped auth-hub rate limits; fetch once per request in `hooks.server.ts` and share via `locals`. → [[000305]]
- Button does nothing, no trace anywhere → empty-condition early returns (e.g. Open with empty link) are silent no-ops invisible to server monitoring; every such path needs user feedback (toast) at minimum. → PM-2026-011
- Infinite scroll never loads the next page → IntersectionObserver fires only on intersection *change*; if the trigger stays in the viewport it never refires. Pattern: unobserve → await callback → rAF → re-observe, reset loading flags in try/finally. → [[000226]]
- Client-side failures invisible to ops → during the fetch storm the server answered healthily in 5-11ms, so no latency/5xx alert fired; browser console errors never reach server logs. FE error tracking and a fetch-rate SLI are required. → PM-2026-039 PM-2026-044

## Configuration
- **SvelteKit Config** (`vite.config.ts`): Configured in `vite.config.ts` via `sveltekit({ ... })`. Sets `paths.base = ""` (root), optional build-time `paths.origin`, and uses `adapter-node`. `version.name` is pinned to `PUBLIC_BUILD_ID` / `GIT_COMMIT_SHA` / `GITHUB_SHA` (falling back to the git SHA, then a timestamp) rather than SvelteKit's default per-build timestamp, so a no-op rebuild does not look like a new deploy; `version.pollInterval` is 5 minutes.
- **Vite Config** (`vite.config.ts`): Configures proxying and aliases. Uses TailwindCSS v4 Vite plugin and oxc minifier.
- **Environment** (defaults below are the values in code; `compose/core.yaml` overrides some of them for the production stack — see the Data Path Overview above):

| Variable | Default (in code) | Description |
|----------|---------|-------------|
| `BACKEND_REST_URL` | http://alt-butterfly-facade:9250 | REST API endpoint. Both `compose/core.yaml` and `compose/dev.yaml` leave this unset, so it always falls back to this code default; `dev.yaml` sets `BACKEND_BASE_URL` instead, which nothing in `src/` reads, so REST calls in that BFF-less stack resolve to a host (`alt-butterfly-facade:9250`) the stack does not define |
| `BACKEND_CONNECT_URL` | http://alt-backend:9101 (code default) | Connect-RPC endpoint. `compose/core.yaml` overrides this to `alt-butterfly-facade:9250` in production; `compose/dev.yaml` overrides it to `alt-backend:9101` |
| `BFF_CONNECT_URL` | http://alt-butterfly-facade:9250 | Connect-RPC endpoint used by `/api/admin/knowledge-home` (`KnowledgeHomeAdminService`) and `/api/v2/alt.admin_monitor.v1.AdminMonitorService/[...path]` |
| `AUTH_HUB_INTERNAL_URL` | https://auth-hub:8443 | Token exchange endpoint (auth-hub's TLS listener; `:8888` answers `/health` only) |
| `KRATOS_INTERNAL_URL` | http://kratos:4433 | Ory Kratos internal URL |
| `KRATOS_PUBLIC_URL` | http://localhost/ory | Ory Kratos public URL used to build browser-facing auth links |
| `SOVEREIGN_METRICS_URL` | http://knowledge-sovereign:9501 | knowledge-sovereign admin API base for `/api/admin/knowledge-home/sovereign` (`/admin/storage/stats`, `/admin/snapshots/*`, `/admin/retention/*`) |
| `SOVEREIGN_ADMIN_TOKEN_FILE` / `SOVEREIGN_ADMIN_TOKEN` | - | Bearer token for knowledge-sovereign `/admin/*`; startup fails if neither is set unless `SOVEREIGN_ADMIN_AUTH=disabled` |

`BACKEND_BASE_URL` and the `PUBLIC_USE_CONNECT_*` feature flags (`PUBLIC_USE_CONNECT_FEEDS` / `_ARTICLES` / `_RSS` / `_STREAMING`) from earlier revisions of this document are no longer read by any source file — the REST→Connect-RPC migration they gated is complete. `compose/dev.yaml` and `compose/frontend-dev.yaml` still set `BACKEND_BASE_URL`, but nothing in `src/` consumes it.

`compose/core.yaml` also sets `BODY_SIZE_LIMIT=32M` on this container. The nginx→Plecto cutover dropped `client_max_body_size 32m`, and Plecto's manifest declares no body limit of its own, so this SvelteKit-level cap (adapter-node's request body limit) is now the only one standing between a POST under `/api/*` (e.g. OPML import) and the container's memory. `compose/dev.yaml` sets it to `Infinity`.

## Development

### Prerequisites
- Bun (runtime and package manager; `bun.lock` is the lockfile — there is no `pnpm-lock.yaml`)

### Commands
```bash
# Start development server
bun dev

# Build for production
bun run build

# Type check
bun run check

# Lint and Format (Biome)
bun run lint
bun run format

# Run unit tests (Vitest — not `bun test`, see alt-frontend-sv/CLAUDE.md)
bun run test

# Run component tests (Vitest in Chromium)
bun run test:client

# Run E2E tests (Playwright against mock servers)
bun run test:e2e
```

### LLM / Dev Notes
- **Runes Mode**: This project strictly uses Svelte 5 Runes. Do not use legacy `export let` or `$:`. Use `$props()` and `$state()`.
- **Base Path**: The app runs at the root (`/`), not `/sv`. Only a handful of `/sv/*` redirect stubs remain for backward compatibility.
- **Tailwind v4**: No `tailwind.config.js` (mostly). Configuration is CSS-first in `src/app.css`.
- **SSR vs CSR**: Data loading happens in `+page.server.ts` (SSR) for initial state, but client-side interactions use `api.ts` (CSR).
- **BFF Boundary**: Most server-side REST and Connect-RPC calls default to `BACKEND_REST_URL` / `BACKEND_CONNECT_URL`, which the Compose deployment (`compose/core.yaml`) points at `alt-butterfly-facade:9250` (the BFF) — except `/api/v1/generate/recaps/*` (→ recap-worker) and `/api/admin/knowledge-home*` (→ knowledge-sovereign), which go direct. The browser talks to this SvelteKit server's own `/api/*` routes for everything except two edge routes Plecto sends browser-direct to alt-backend: the signed `/v1/images/proxy/*` OG-image proxy and the vestigial `/api/v1/sse/*` fallback (see Data Path Overview above).
- **Generated Protobufs**: `src/lib/gen/` contains generated TypeScript from protobuf definitions. Do not edit manually.
