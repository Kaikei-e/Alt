---
title: Acolyte Degraded Mode Operations
date: 2026-04-11
tags:
  - runbook
  - acolyte
  - operations
  - degraded-mode
---

# Acolyte Degraded Mode Operations

## Overview

This runbook covers Acolyte operations when external dependencies are unavailable or degraded. The system can operate in limited modes depending on which services are affected.

## Dependency Health Matrix

| Dependency | Impact When Down | Degraded Behavior |
|------------|------------------|-------------------|
| acolyte-db | Full outage | No operations possible |
| news-creator-backend (Gemma4) | Generation blocked | Existing reports readable, new runs fail |
| search-indexer | Evidence retrieval blocked | Runs fail at Gatherer node |
| alt-butterfly-facade | API blocked | BFF is the only allowed mTLS peer (`MTLS_ALLOWED_PEERS=alt-butterfly-facade`); plaintext `:8090` is health-only (`401` on Connect RPCs) |

## Symptoms

### LLM Unavailable

**Indicators:**
- `ReadTimeout` errors in logs
- `ConnectTimeout` errors
- Runs stuck in `running` status
- `Pipeline crashed` log entries

**Log patterns:**
```
[ERROR] Pipeline crashed: ReadTimeout: timed out
[ERROR] LLM call failed: ConnectTimeout: Unable to connect to host
```

### Database Connection Lost

**Indicators:**
- `ConnectionError` in logs
- All API calls fail with 500
- No new runs can be started

**Log patterns:**
```
[ERROR] Database connection failed: ConnectionRefusedError
[ERROR] Pool exhausted: cannot acquire connection
```

### search-indexer Down

**Indicators:**
- Runs fail at Gatherer node
- `evidence` array is empty
- `404 Not Found` from search-indexer

**Log patterns:**
```
[ERROR] GathererNode failed: HTTPStatusError: 404 Not Found
[WARNING] No evidence retrieved for query
```

## Investigation Steps

### 1. Check Service Health

```bash
# Check acolyte-orchestrator liveness (in-container health-only listener)
docker compose -f compose/compose.yaml -p alt exec acolyte-orchestrator \
  curl -fsS http://localhost:8090/health

# Check Connect-RPC health via BFF (dials acolyte-orchestrator:9443 over mTLS)
curl -fsS http://localhost:9250/alt.acolyte.v1.AcolyteService/HealthCheck \
  -H "Content-Type: application/json" \
  -H "X-Alt-Backend-Token: $BACKEND_TOKEN" \
  -d '{}'

# Check acolyte-db
docker exec -it acolyte-db pg_isready -U acolyte_user

# Check news-creator (proxy) / news-creator-backend (Ollama). news-creator
# is published to the host at 127.0.0.1:11434; it exposes no Ollama-style
# /api/tags route (only /health, /health/deep, and its own summarize/
# generate/chat routes) -- /api/tags exists only on the Ollama runner
# itself, published separately at 127.0.0.1:11435.
curl -s http://localhost:11434/health

# Check search-indexer (port 9300) and Meilisearch (port 7700)
curl -s http://localhost:9300/health
curl -s http://localhost:7700/health
```

### 2. Check Active Runs

```bash
docker exec -it acolyte-db psql -U acolyte_user -d acolyte -c \
  "SELECT run_id, report_id, run_status, started_at, failure_message 
   FROM report_runs 
   WHERE run_status IN ('pending', 'running') 
   ORDER BY started_at DESC LIMIT 10;"
```

### 3. Check Recent Failures

```bash
docker exec -it acolyte-db psql -U acolyte_user -d acolyte -c \
  "SELECT run_id, failure_code, failure_message, finished_at 
   FROM report_runs 
   WHERE run_status = 'failed' 
   ORDER BY finished_at DESC LIMIT 10;"
```

### 4. Check Logs

```bash
docker compose -f compose/compose.yaml -p alt logs acolyte-orchestrator --tail=100 | grep -E "(ERROR|WARN|crashed|failed)"
```

## Resolution Procedures

### LLM Recovery

1. **Verify news-creator/news-creator-backend is running:**
   ```bash
   docker compose -f compose/compose.yaml -p alt ps news-creator news-creator-backend
   ```

2. **Restart news-creator-backend if needed:**
   ```bash
   docker compose -f compose/compose.yaml -p alt restart news-creator-backend
   ```

3. **Wait for model load** (Gemma4 E4B takes ~30s to load)

4. **Resume failed runs.** `scripts/` is not part of the acolyte-orchestrator
   image (the Dockerfile COPYs only `main.py` and `acolyte/`) -- run this on
   the host from `acolyte-orchestrator/` instead:
   ```bash
   cd acolyte-orchestrator
   export ACOLYTE_DB_DSN="postgresql://acolyte_user:$(cat ../secrets/acolyte_db_password.txt)@localhost:5439/acolyte"
   export NEWS_CREATOR_URL="http://localhost:11434"
   export SEARCH_INDEXER_URL="http://localhost:9300"
   export CHECKPOINT_ENABLED=true
   uv run python scripts/resume_run.py --run-id <run_id>
   ```

### Database Recovery

1. **Check acolyte-db container:**
   ```bash
   docker compose -f compose/compose.yaml -p alt ps acolyte-db
   ```

2. **Restart if needed:**
   ```bash
   docker compose -f compose/compose.yaml -p alt restart acolyte-db
   ```

3. **Wait for migrations:**
   ```bash
   docker compose -f compose/compose.yaml -p alt logs acolyte-db-migrator --tail=20
   ```

4. **Restart orchestrator** to re-establish connection pool:
   ```bash
   docker compose -f compose/compose.yaml -p alt restart acolyte-orchestrator
   ```

### search-indexer Recovery

1. **Check search-indexer and Meilisearch:**
   ```bash
   docker compose -f compose/compose.yaml -p alt ps search-indexer meilisearch
   ```

2. **Restart search-indexer:**
   ```bash
   docker compose -f compose/compose.yaml -p alt restart search-indexer
   ```

3. **Verify search works:**
   ```bash
   # Probe search-indexer health and deep Meilisearch connectivity:
   curl -s http://localhost:9300/health
   curl -s http://localhost:9300/health/deep

   # Or query search-indexer REST API on port 9300 (user_id is mandatory):
   curl -s "http://localhost:9300/v1/search?q=test&user_id=00000000-0000-0000-0000-000000000000"
   ```

4. **Failed runs must be restarted** (Gatherer failures are not resumable via checkpoint)

## Degraded Mode Operations

### Read-Only Mode

When LLM or search-indexer is down but database is healthy:

- `GetReport` works
- `ListReports` works
- `GetReportVersion` works
- `ListReportVersions` works
- `CreateReport` works (creates record, no generation)
- `StartReportRun` will queue but jobs will fail

### Manual Workarounds

**Skip Gatherer with cached evidence:**
Not currently supported. Evidence retrieval is mandatory.

**Use alternative LLM:**
Update `ACOLYTE_LLM_URL` in environment and restart orchestrator.

## Verification

After recovery, verify:

1. **Health check passes:**
   ```bash
   docker compose -f compose/compose.yaml -p alt exec acolyte-orchestrator \
     curl -fsS http://localhost:8090/health

   curl -fsS http://localhost:9250/alt.acolyte.v1.AcolyteService/HealthCheck \
     -H "Content-Type: application/json" \
     -H "X-Alt-Backend-Token: $BACKEND_TOKEN" \
     -d '{}'
   ```

2. **New run completes:**

   Plaintext `:8090` rejects Connect RPCs with `401` (`PEER_IDENTITY_STRICT=true`);
   call through the BFF (`alt-butterfly-facade` on `:9250`, which dials `:9443`
   over mTLS) or use the `/acolyte/new` UI route:

   ```bash
   # Create test report
   curl -s http://localhost:9250/alt.acolyte.v1.AcolyteService/CreateReport \
     -H "Content-Type: application/json" \
     -H "X-Alt-Backend-Token: $BACKEND_TOKEN" \
     -d '{"title":"Recovery Test","report_type":"weekly_briefing"}'

   # Start run
   curl -s http://localhost:9250/alt.acolyte.v1.AcolyteService/StartReportRun \
     -H "Content-Type: application/json" \
     -H "X-Alt-Backend-Token: $BACKEND_TOKEN" \
     -d '{"report_id":"<uuid>"}'

   # Check status
   curl -s http://localhost:9250/alt.acolyte.v1.AcolyteService/GetRunStatus \
     -H "Content-Type: application/json" \
     -H "X-Alt-Backend-Token: $BACKEND_TOKEN" \
     -d '{"run_id":"<uuid>"}'
   ```

3. **No stuck runs:**
   ```bash
   docker exec -it acolyte-db psql -U acolyte_user -d acolyte -c \
     "SELECT COUNT(*) FROM report_runs WHERE run_status = 'running' AND started_at < NOW() - INTERVAL '30 minutes';"
   ```
