# alt-frontend-sv

SvelteKit frontend for the Alt platform. One set of screens serves phones, tablets and desktops at the root `/` path.

Reference architecture, state management, and configuration are documented in [docs/services/alt-frontend-sv.md](../docs/services/alt-frontend-sv.md).

## Tech Stack

| Component   | Technology                                  |
| ----------- | ------------------------------------------- |
| Framework   | SvelteKit 3.5 + Svelte 5.61                 |
| Runtime     | Bun 1.x                                     |
| Styling     | TailwindCSS v4 + bits-ui                    |
| API         | Connect-RPC + REST                          |
| Auth        | Ory Kratos via auth-hub                     |
| Testing     | Vitest (unit, component) + Playwright (E2E) |
| Lint/Format | Biome                                       |

## Quick Start

```bash
# Install dependencies
bun install

# Start development server
bun dev

# Build for production
bun run build

# Type check
bun run check

# Run tests
bun run test          # Unit tests (vitest — do not use bare `bun test`)
bun run test:client   # Component tests (Vitest in Chromium)
bun run test:e2e      # E2E tests (builds the app and uses mock servers; no stack needed)

# Lint and format
bun run lint
bun run format
```

## Routes Structure

```
src/routes/
├── +page.svelte           # Landing page (signed-in readers go to /today)
├── (app)/                 # Authenticated application routes
│   ├── today/             # Today: the reading queue
│   ├── feeds/             # Library, Favorites, Viewed, Swipe, Gallery, Tag Trail, Tag Verse
│   ├── articles/          # Article page, articles by tag
│   ├── knowledge/         # Themes and Takeaways
│   ├── search/            # Search
│   ├── recap/             # 3-Day Recap, Topic Cards, Morning Letter, Job Status
│   ├── dashboard/         # Daily Pulse
│   ├── augur/             # Ask Augur and its History
│   ├── acolyte/           # Acolyte Reports
│   ├── stats/             # Statistics
│   ├── admin/             # Knowledge Home and System Monitor (admins only)
│   ├── settings/          # Feeds and Notifications
│   └── menu/              # Menu (phone)
├── login/, register/      # Sign-in and registration
├── auth/                  # Alternative login flow
├── eval-dashboard/        # Recap Evaluation (admins only)
└── api/                   # SvelteKit API endpoints
```

## Design

Every screen is built from the tokens in `src/app.css`, the classes in `src/lib/ui/ui.css` and the parts in `src/lib/ui/`. `src/lib/ui/design-rules.test.ts` fails when a screen brings its own.

- [Design language](./docs/DESIGN_LANGUAGE.md): the rules, and which part to use where
- [Kinds of screen](./docs/design/screens.md)
- [Wording and dates](./docs/design/writing.md)

The screenshots in the top-level README come from `tests/readme-capture/`. After a change to how those screens look, run `bun run capture:readme`; it needs `cwebp` and access to Google Fonts.

## Development Notes

- **Base Path**: App runs at `/`.
- **Testing**: Use `bun run test` (vitest), never bare `bun test`.
- **Runes Only**: Do not use legacy `export let` or `$:` syntax.
- **TailwindCSS v4**: CSS-first configuration in `src/app.css`.
- **TypeScript**: Pinned to TypeScript 6; do not upgrade to TS 7 (see `CLAUDE.md`).

## Related Documentation

- [Workflow Guidelines](./CLAUDE.md)
- [Architecture Details](../docs/services/alt-frontend-sv.md)
- [Project CLAUDE.md](../CLAUDE.md)
