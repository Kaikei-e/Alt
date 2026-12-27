# syntax=docker/dockerfile:1.7
# ==============================================================================
# alt-frontend-sv Dockerfile
# SvelteKit + Bun multi-stage build
# ==============================================================================

FROM oven/bun:1.4.5-alpine@sha256:da816670775f4c2b4e990b6b1847cf5540dcdc721a42033dd331ce7a88ba6a3b AS base
WORKDIR /app

# ---------- Install (dev + prod in one stage, per Bun official guide) ----------
FROM base AS install
RUN --mount=type=cache,id=bun-alt-frontend-sv,target=/root/.bun/install/cache \
    mkdir -p /temp/dev /temp/prod

COPY --link package.json bun.lock /temp/dev/
RUN --mount=type=cache,id=bun-alt-frontend-sv,target=/root/.bun/install/cache \
    cd /temp/dev && bun install --frozen-lockfile

COPY --link package.json bun.lock /temp/prod/
RUN --mount=type=cache,id=bun-alt-frontend-sv,target=/root/.bun/install/cache \
    cd /temp/prod && bun install --frozen-lockfile --production

# ---------- Build ----------
# Build runs on Node rather than Bun: SvelteKit 3 ends its analyse/prerender worker
# threads with process.exit(), which under Bun exits the whole vite build with
# status 0 before the adapter writes /app/build.
FROM node:24.21.0-alpine@sha256:ebfe2f90462722a7a4de65e91990e97fe0d401c70e0e762c5b53302f905ec1c1 AS builder
WORKDIR /app
COPY --link --from=install /temp/dev/node_modules ./node_modules
COPY --link . .
# Stable SvelteKit app version (see vite.config.ts). Placed after COPY layers
# so commit-SHA changes do not invalidate COPY cache across commits. CI passes
# the commit SHA; .git is dockerignored, so without this the build falls back
# to a timestamp.
ARG GIT_COMMIT_SHA=""
ENV GIT_COMMIT_SHA=${GIT_COMMIT_SHA}
ENV NODE_ENV=production
RUN --mount=type=cache,id=vite-alt-frontend-sv,target=/app/node_modules/.vite \
    --mount=type=cache,id=sveltekit-alt-frontend-sv,target=/app/.svelte-kit \
    npm run prepare && npm run build

# ---------- Runtime ----------
FROM oven/bun:1.4.5-alpine@sha256:da816670775f4c2b4e990b6b1847cf5540dcdc721a42033dd331ce7a88ba6a3b AS runner
WORKDIR /app

ENV NODE_ENV=production \
    PORT=4173 \
    HOST=0.0.0.0

RUN addgroup -g 1001 -S sveltekit && \
    adduser -u 1001 -S -G sveltekit sveltekit

COPY --link --from=builder --chown=1001:1001 /app/build ./build
COPY --link --from=install --chown=1001:1001 /temp/prod/node_modules ./node_modules
COPY --link --chown=1001:1001 package.json ./

USER sveltekit
EXPOSE 4173
CMD ["bun", "build/index.js"]
