# alt-frontend-sv/CLAUDE.md

## Overview

Primary frontend. **SvelteKit 3.x**, **Svelte 5 Runes**, **TailwindCSS v4**, **TypeScript**. Serves at root path (`/`).

> Details: `docs/services/alt-frontend-sv.md`

## Commands

```bash
# Test (TDD first)
bun run test                                        # Server/unit (vitest — DO NOT use `bun test`)
bun run test:client                                 # Component tests in Playwright Chromium (VITEST_BROWSER=true)
../scripts/altharness/alt-harness frontend-e2e run  # Affected Playwright E2E (mock-backed, no Docker stack; commit-gated)
bun run test:e2e:integration                        # Live-stack integration E2E (requires ALT_RUNTIME_URL)

# Dev
bun dev

# Lint & Type Check & Build
bun run lint && bun run format
bun run check && bun run build   # svelte-check (tsc). --tsgo は使用不可 — 下記参照
```

## TypeScript 7 を採用しない理由

**`typescript` は `^6.0.3` に固定する。TS7 へ上げてはいけない。** 2026-12-14 時点で
経路はまだ塞がっている。

1. **`typescript@7.0.2`（latest 安定版）では `svelte-check` の既定モードが起動しない。**
   `svelte-check@4.8.0` は `typescript` の major が 7 以上だと既定モードを拒否する
   （"default mode needs TypeScript 5 or 6"）。peer も
   `@sveltejs/kit@3.5.3` / `svelte-check@4.8.0` とも `^6.0.0 || ^7.1.0` で、7.0.2 は
   どちらにも入らない。実験的な TypeScript 7 経路は 7.1 以上を要求するが、2026-12-14
   時点の 7.1 は `7.1.1-rc` までで安定版がない。根本原因は `typescript@7.0.2` が Go
   実装で JS コンパイラ API を公開しなくなったこと — `svelte2tsx` が必要とする
   `LanguageService` が 7.0 系には無い。
2. **TS6 と TS7 を併存させ `--tsgo` を付ける経路は、このコードベースでハングする。**
   2026-08-02 に `@typescript/native@npm:typescript@7.0.2` (stable GA) で実測:
   診断出力ゼロのまま RSS が単調増加し、2分19秒で 7.5GB、約 50MB/秒 で増え続けたため
   OOM 前に強制停止。通常の `svelte-check` (tsc) は同一ツリー 7120 files を約 20 秒 /
   0 errors で完走する。2026-07-08 の撤退時 (nightly `7.0.0-dev.20260707.2`) と同じ
   症状が **stable でも再現する**ため、「悪い nightly を踏んだだけ」ではない。
   `svelte-check@4.8.0` は 7.1+ を content mapper 経路に切り替えるが、7.1 安定版が
   無いあいだはこの実測を覆せない。

再評価の条件は 2 つとも満たされたとき: TS 7.1 が安定版として出荷され、かつ
`--tsgo`（または 7.1 を `typescript` にした既定経路）がこのコードベースで
メモリを単調増加させずに完走すること (sveltejs/language-tools#3063 / #2733)。

## TDD Workflow

**IMPORTANT**: Write failing tests BEFORE implementation.

- **Component**: Use `@testing-library/svelte`, mock API calls
- **Store**: Test Runes reactivity in isolation
- **E2E**: Page Object Model in `tests/e2e/`

## Critical Rules

1. **Runes Only**: Use `$state`, `$derived`, `$effect`, `$props` - NEVER legacy syntax; use `$app/state` instead of `$app/stores`
2. **Root Path & Imports**: App runs at `/` (configured in `vite.config.ts`, no `svelte.config.js`) - use `#lib/...` subpath imports instead of `$lib`, and `$app/env/private` instead of `$env/dynamic`
3. **TailwindCSS v4**: CSS-first config in `src/app.css` - no `tailwind.config.js`
4. **Biome**: Run `bun run lint && bun run format` before commits
