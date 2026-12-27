---
title: Alt Platform Backup & Restore Runbook
date: 2026-04-11
tags:
  - runbook
  - backup
  - operations
---

# Alt Platform Backup & Restore Runbook

This runbook provides operational procedures for the Alt platform backup system.

## Overview

The Alt platform uses a 3-2-1 backup strategy:
- **3 copies** of data (production + local backup + offsite)
- **2 different media** (Docker volumes + Restic repository)
- **1 offsite** copy (via Tailscale VPN)

### Backup Tiers

| Tier | Location | Retention | Purpose |
|------|----------|-----------|---------|
| Warm | `/backups/restic-repo/` | 24 hourly, 7 daily, 4 weekly, 3 monthly | Local disaster recovery, including the PostgreSQL dumps |
| Cold | Remote server (via `REMOTE_REPO`) | Configurable (default: 30 daily, 12 weekly, 6 monthly) | Offsite disaster recovery |

restic runs `pg_dump` itself (`restic backup --stdin-from-command`, snapshot path `postgres/<name>.dump`, tags `pg-dump` and `pg-<name>`). It saves no snapshot when `pg_dump` fails, so restore and metrics never see a failed dump, and no plaintext dump file exists on the host. Dump files left in `/backups/postgres/` by earlier runs are plaintext; once a streamed snapshot has been verified with `restore-verify.sh`, remove that directory. The backup run requires a non-empty Restic password file and fails otherwise.

Every script except `restore-verify.sh` runs inside the `alt-backup` container, where `restic`, `pg_dump` 18 and `ssh` are. `restore-verify.sh` needs Docker and runs on the host.

### Turning the Schedule On

1. Use a checkout that stays in place. `compose/backup.yaml` mounts `../backups` relative to itself, so a container started from a directory that a later deploy replaces writes into a repository that disappears with it.
2. Provide `scripts/backup/alt-backup.env`, the offsite SSH key and the pinned host key (see `deploy/host-prereqs.yaml`). In the env file set:
   - `ALT_DB_USER`, when the superuser of `alt-db` is not `alt_db_user`
   - `REMOTE_REPO` and `TAILSCALE_HOST`. Without `REMOTE_REPO` there are no offsite metrics
   - `BACKUP_RECAP_DB`, `BACKUP_RAG_DB`, `BACKUP_PACT_DB` and `BACKUP_ACOLYTE_DB` to `true` on a host that runs these databases. The default `auto` skips a database that is not running, and the run still succeeds

   The health check URLs (`HEALTHCHECK_HOURLY_URL`, `HEALTHCHECK_DAILY_URL`, `HEALTHCHECK_OFFSITE_URL`) go into the host's `.env` instead. Compose sets them from there, so a value in `alt-backup.env` has no effect.
3. Decide how many ClickHouse backups to keep. Every daily run writes a new full `backup_<timestamp>` to `CLICKHOUSE_BACKUP_HOST_PATH`, and nothing removes old ones. `BACKUP_CLICKHOUSE=false` turns them off.
4. Start it and prove one complete cycle by hand:

   ```bash
   docker compose -f compose/compose.yaml -p alt --profile backup up -d --build restic-backup
   docker exec alt-backup /scripts/backup-all.sh --init
   docker exec alt-backup restic cat config   # "version" must be 2; version 1 does not compress. See `restic migrate upgrade_repo_v2`
   docker exec alt-backup /scripts/sync-offsite.sh --verify
   docker exec alt-backup cat /backups/metrics/backup_metrics.prom
   ```

   Then run `restore-verify.sh` on the host, as described under Restore Verification.
5. Make Prometheus collect `backups/metrics/*.prom` (node_exporter textfile collector). Until then every `backup_*` alert except `backup-signal-missing` stays silent.

### Data Priority

| Priority | Data | RPO | RTO |
|----------|------|-----|-----|
| CRITICAL | alt-db, kratos-db, recap-db, rag-db, pact-db, knowledge-sovereign-db, pre-processor-db, acolyte-db | 1 hour | 4 hours |
| HIGH | Meilisearch, ClickHouse, the internal CA (`step_ca_data`) | 24 hours | 8 hours |
| MEDIUM | Redis Streams, OAuth tokens | 24 hours | 4 hours |
| LOW | Prometheus, Grafana, Ollama models | N/A | Regenerable |

---

## Daily Operations

### Verify Backup Status

```bash
# Check latest Restic snapshots
docker exec alt-backup restic snapshots --latest 5

# Check PostgreSQL dump snapshots (dumps are streamed into the encrypted repository, never written as files)
docker exec alt-backup restic snapshots --tag pg-dump --latest 5

# Check backup metrics
docker exec alt-backup cat /backups/metrics/backup_metrics.prom

# View recent backup logs
docker exec alt-backup sh -c 'tail -n 100 /backups/logs/backup_*.log' | grep -E "(SUCCESS|ERROR|WARN)"
```

### Manual Backup

```bash
# Full backup (all databases + volumes)
docker exec alt-backup /scripts/backup-all.sh

# PostgreSQL only
docker exec alt-backup /scripts/backup-all.sh --pg-only

# Volumes only (skip database dumps)
docker exec alt-backup /scripts/backup-all.sh --volumes-only

# Dry run (see what would be backed up)
docker exec alt-backup /scripts/backup-all.sh --dry-run
```

### Check Offsite Sync

```bash
# Verify Tailscale connectivity
docker exec alt-backup /scripts/sync-offsite.sh --check-only

# View remote snapshots
docker exec alt-backup restic -r sftp:backup-server:/backups/alt/restic-repo snapshots

# Manual sync
docker exec alt-backup /scripts/sync-offsite.sh
```

---

## Restore Procedures

### Scenario 1: Restore Single PostgreSQL Database

Use this when you need to restore a specific database without affecting others.

The restore runs in the backup container. Its PostgreSQL 18 client wrote the dump, and the older `pg_restore` in the PostgreSQL 16 containers cannot read it. Everything happens in one transaction, so after an error the database is as it was.

```bash
# 1. Define the restore once per shell
restore_db() {
    docker exec alt-backup bash -c '
        set -euo pipefail
        PGPASSWORD="$(cat "/run/secrets/$4")"
        export PGPASSWORD
        restic dump "${5:-latest}" "/postgres/$1.dump" --tag "pg-$1" \
            | pg_restore --clean --if-exists -f - \
            | sed "/^SET transaction_timeout = 0;\$/d" \
            | psql -X -q -o /dev/null -v ON_ERROR_STOP=1 --single-transaction -h "$1" -U "$2" -d "$3"
    ' restore_db "$@"
}

# 2. List available dumps, and stop the services that use the database
docker exec alt-backup restic snapshots --tag pg-kratos-db
docker compose -f compose/compose.yaml -p alt stop kratos

# 3. Restore: database, user, database name, secret, and optionally a snapshot ID.
#    Without an ID the newest dump is used. If that one was made after the damage, pass an older ID
restore_db kratos-db kratos_user kratos kratos_db_password && echo restored

# 4. Start the services again
docker compose -f compose/compose.yaml -p alt start kratos
```

The `sed` drops a setting that PostgreSQL 16 does not know. A dump does not contain roles. When a role is missing, the restore stops with its name; create it (`CREATE ROLE <name> LOGIN`, with the password of the service that uses it) and repeat.

### Scenario 2: Restore a Volume That Is Not a Database

Never restore a PostgreSQL volume from a snapshot. The copies leave out `pg_wal`, and PostgreSQL refuses to start from them (`could not locate a valid checkpoint record`). Use Scenario 1.

Volume copies carry the tag `scheduled`. Always select it, because the newest snapshot of all is an hourly dump without `/data`.

```bash
# 1. List available volume copies
docker exec alt-backup restic snapshots --tag scheduled

# 2. Stop the service that uses the volume
docker compose -f compose/compose.yaml -p alt stop grafana

# 3. Copy the files back
#    This replaces everything in the volume, and leaves it as it was when the copy cannot be read
restore_volume() {
    local copy status
    copy="$(mktemp -p "${TMPDIR:-/var/tmp}")"
    docker exec alt-backup restic restore latest --tag scheduled --include "/data/$1" --target /tmp/restore &&
        docker cp "alt-backup:/tmp/restore/data/$1/." - > "$copy" &&
        docker run --rm -i -v "alt_$1:/data" busybox sh -c 'find /data -mindepth 1 -delete && tar -xp -C /data' < "$copy"
    status=$?
    rm -f "$copy"
    docker exec alt-backup rm -rf /tmp/restore
    return $status
}
restore_volume grafana_data && echo restored

# 4. Start the service
docker compose -f compose/compose.yaml -p alt start grafana
```

### Scenario 3: Full Disaster Recovery

Use this when recovering from complete data loss.

```bash
# 1. Install Docker and Docker Compose, clone the repository, and copy ./secrets/ from its secure location

# 2. Start the backup container without its scheduler. Otherwise the next hourly dump of a
#    database that is still empty becomes "latest", and step 6 restores that one
docker compose -f compose/compose.yaml -p alt run -d --build --no-deps --name alt-backup \
    --entrypoint sleep restic-backup infinity

# 3. If the local repository is lost, fetch it from the offsite copy
docker exec alt-backup sh -ec '
    export RESTIC_FROM_PASSWORD_FILE="$RESTIC_PASSWORD_FILE" RESTIC_FROM_REPOSITORY=sftp:backup-server:/backups/alt/restic-repo
    restic init --copy-chunker-params
    restic copy'

# 4. Copy the volumes that are not databases (restore_volume from Scenario 2)
#    step_ca_data has to be back before anything starts step-ca, which would otherwise create a new CA.
#    It goes with the pki-agent-*-jwk.txt files in ./secrets/ of the same age. When they do not match,
#    services cannot enroll until you run pki-agent/scripts/bootstrap-pki-provisioner.sh
for vol in step_ca_data meili_data clickhouse_data redis-streams-data oauth_token_data prometheus_data grafana_data; do
    restore_volume "$vol" && echo "restored $vol" || echo "FAILED $vol"
done

# 5. Start the empty databases
docker compose -f compose/compose.yaml -p alt up -d --wait \
    db kratos-db knowledge-sovereign-db pre-processor-db recap-db rag-db pact-db acolyte-db

# 6. Restore every database (restore_db from Scenario 1). Columns: database, user, database name, secret.
#    For alt-db, migrations created some roles, so expect to create the ones that the restore names
while read -r db user name secret; do
    restore_db "$db" "$user" "$name" "$secret" && echo "restored $db" || echo "FAILED $db"
done <<'EOF'
alt-db alt_db_user alt postgres_password
kratos-db kratos_user kratos kratos_db_password
knowledge-sovereign-db sovereign knowledge_sovereign sovereign_db_password
pre-processor-db pp_user pre_processor pp_db_password
recap-db recap_user recap recap_db_password
rag-db rag_user rag_db rag_db_password
pact-db pact pact pact_db_password
acolyte-db acolyte_user acolyte acolyte_db_password
EOF

# 7. Start everything else, check it, and then turn the schedule on again
docker compose -f compose/compose.yaml -p alt up -d
curl http://localhost:9000/v1/health
curl http://localhost:7700/health
curl http://127.0.0.1:3001/api/health
docker rm -f alt-backup
docker compose -f compose/compose.yaml -p alt --profile backup up -d restic-backup
```

### Point-in-Time Recovery

Not available. No WAL is archived, so the latest hourly dump is the best recovery point.

---

## Using altctl for Backup/Restore

The `altctl` CLI makes plain copies of the volumes on the same host. They are **not encrypted**, and they contain the databases, the OAuth tokens and the internal CA's private key with its password. Do not copy `./backups/<timestamp>/` anywhere without encrypting it first. The offsite copy comes from Restic, which encrypts.

Build `altctl` from the current checkout before you use it (`cd altctl && make build`). Older builds empty a volume before they read the archive.

```bash
# Create backup
altctl migrate backup

# List backups
altctl migrate list

# Verify backup integrity
altctl migrate verify --backup ./backups/20260131_030000

# Restore (requires --force if containers are running)
altctl migrate restore --from ./backups/20260131_030000

# Full restore with force
altctl migrate restore --from ./backups/20260131_030000 --force
```

A volume is replaced only after its archive has been extracted completely next to the current data, so it needs free space for both. When a restore fails, the volume keeps what it had; when it was interrupted, the next restore of that volume first puts the old data back.

---

## Restore Verification

`restore-verify.sh` restores the latest backup into temporary containers. It is not scheduled anywhere: the backup container has no Docker access, and the script refuses to run there. Schedule it weekly on the host, for example in root's crontab (the files under `backups/` belong to root):

```bash
# Sunday 06:00. BACKUP_ROOT is the host directory that the backup container sees as /backups.
# TMPDIR needs room for a complete copy of the volumes, so do not point it at a tmpfs.
0 6 * * 0  cd /path/to/Alt && BACKUP_ROOT="$PWD/backups" RESTIC_REPOSITORY=/backups/restic-repo TMPDIR=/var/tmp ./scripts/backup/restore-verify.sh
```

Until it has run once, `backup_restore_verify_last_timestamp` is 0.

### What It Verifies

1. **Restic Snapshot**: Restores the latest volume snapshot (tag `scheduled`, or the one given with `--snapshot`) to a temporary directory
2. **PostgreSQL Dumps**: Fetches `postgres/<name>.dump` from the latest `pg-<name>` snapshot of each database into a private temporary directory, spins up temporary PostgreSQL containers and attempts `pg_restore`
3. **Volume Data**: Fails when `db_data_17`, `kratos_db_data`, `knowledge-sovereign-db-data`, `pre_processor_db_data` or `step_ca_data` is missing or empty. Other empty volumes are listed and counted separately
4. **Metrics**: Writes Prometheus metrics for monitoring

### Manual Verification

```bash
# Run full verification (set BACKUP_ROOT, RESTIC_REPOSITORY and TMPDIR as above)
./scripts/backup/restore-verify.sh

# Verify specific snapshot
./scripts/backup/restore-verify.sh --snapshot abc123

# Skip PostgreSQL verification
./scripts/backup/restore-verify.sh --skip-pg

# Dry run
./scripts/backup/restore-verify.sh --dry-run

# Keep temporary resources for inspection
./scripts/backup/restore-verify.sh --skip-cleanup
```

### Monitoring

The result is written to `/backups/metrics/backup_restore_verify.result`. The next run of `backup-metrics.sh` copies it into `backup_metrics.prom`:
- `backup_restore_verify_last_timestamp` - When the last verification ran
- `backup_restore_verify_success` - Whether it passed (0/1)
- `backup_restore_verify_duration_seconds` - How long it took

Grafana alerts:
- **backup-restore-verify-stale**: Warning if verification hasn't run in 8 days
- **backup-restore-verify-failed**: Critical if the last verification failed

### Troubleshooting Verification Failures

```bash
# Check verification logs
ls -lt /backups/logs/restore-verify-*.log | head -5
tail -100 /backups/logs/restore-verify-*.log

# Check metrics
cat /backups/metrics/backup_restore_verify.result

# Run with verbose output
./scripts/backup/restore-verify.sh 2>&1 | tee /tmp/verify-debug.log
```

---

## Troubleshooting

### Backup Not Running

**Symptoms**: No new snapshots, stale metrics

**Check**:
```bash
# Is the container running? "unhealthy" means that no backup has succeeded for 3 hours
docker ps --filter name=alt-backup
docker inspect --format '{{range .State.Health.Log}}{{.Output}}{{end}}' alt-backup

# What did the scheduler run?
docker logs --since 24h alt-backup
```

**Fix**:
```bash
# Start the container
docker compose -f compose/compose.yaml -p alt --profile backup up -d restic-backup

# Run a backup now
docker exec alt-backup /scripts/backup-all.sh
```

### Restic Repository Locked

**Symptoms**: `Fatal: unable to create lock`

**Fix**:
```bash
# Check for stale locks
docker exec alt-backup restic list locks

# Remove stale locks (be careful!)
docker exec alt-backup restic unlock

# If still locked, check for running processes
docker exec alt-backup ps aux | grep restic
```

### Disk Space Full

**Symptoms**: Backup fails with "no space left on device"

**Fix**:
```bash
# Check disk usage
df -h /backups

# Prune Restic repository
docker exec alt-backup restic forget \
    --keep-hourly 6 \
    --keep-daily 3 \
    --keep-weekly 2 \
    --prune

# Check Restic repository size
docker exec alt-backup restic stats
```

### Offsite Sync Failing

**Symptoms**: Remote snapshots are stale, connectivity errors

**Check**:
```bash
# Check Tailscale
tailscale status
tailscale ping backup-server

# Check SSH
docker exec alt-backup ssh backup-server 'echo OK'

# Check sync logs
docker exec alt-backup sh -c 'cat /backups/logs/sync-offsite-*.log' | tail -50
```

**Fix**:
```bash
# Reconnect Tailscale
sudo tailscale up

# Test manual sync
docker exec alt-backup /scripts/sync-offsite.sh --check-only

# Re-run sync
docker exec alt-backup /scripts/sync-offsite.sh
```

### Corrupted Backup

**Symptoms**: Restic check fails, restore errors

**Check**:
```bash
# Verify repository integrity
docker exec alt-backup restic check

# Check specific snapshot
docker exec alt-backup restic check --read-data-subset=1%
```

**Fix**:
```bash
# If corruption is limited, repair
docker exec alt-backup restic repair index
docker exec alt-backup restic repair snapshots

# If severe, replace the local repository with the offsite copy
docker exec alt-backup sh -c '
    export RESTIC_FROM_PASSWORD_FILE="$RESTIC_PASSWORD_FILE"
    mv /backups/restic-repo /backups/restic-repo-corrupted
    restic init && restic copy --from-repo sftp:backup-server:/backups/alt/restic-repo'
```

---

## Maintenance

### Weekly Tasks

- [ ] Review backup logs for warnings
- [ ] Verify Healthchecks.io status
- [ ] Check Prometheus metrics in Grafana
- [ ] Verify offsite sync is current

### Monthly Tasks

- [ ] Perform test restore of one database
- [ ] Run `restic check` on both local and remote repos
- [ ] Review and update retention policies if needed
- [ ] Verify Tailscale connectivity
- [ ] Test alert notifications

### Quarterly Tasks

- [ ] Full disaster recovery drill
- [ ] Measure actual RTO/RPO
- [ ] Review and update this runbook
- [ ] Rotate Restic password (update in secrets)
- [ ] Verify backup encryption

---

## Configuration Reference

### Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `RESTIC_REPOSITORY` | Path to Restic repository | `/backups/restic-repo` |
| `RESTIC_PASSWORD_FILE` | Path to password file | `/run/secrets/restic_password` |
| `BACKUP_DIR` | Base backup directory | `/backups` |
| `HEALTHCHECK_HOURLY_URL`, `HEALTHCHECK_DAILY_URL` | Healthchecks.io ping URLs of the hourly and the daily run | `HEALTHCHECK_URL` |
| `HEALTHCHECK_OFFSITE_URL` | Healthchecks.io ping URL of the offsite copy | (none) |
| `HEALTHCHECK_URL` | One ping URL for the hourly and the daily run | (none) |
| `TAILSCALE_HOST` | Offsite backup server | `backup-server` |
| `REMOTE_REPO` | Remote Restic repository | `sftp:${TAILSCALE_HOST}:/backups/alt/restic-repo` |
| `REMOTE_KEEP_DAILY` | Remote daily retention | `30` |
| `REMOTE_KEEP_WEEKLY` | Remote weekly retention | `12` |
| `REMOTE_KEEP_MONTHLY` | Remote monthly retention | `6` |

### File Locations

| Path | Purpose |
|------|---------|
| `/backups/restic-repo/` | Local Restic repository |
| `/backups/logs/` | Backup operation logs |
| `/backups/metrics/` | Prometheus metrics |
| `./scripts/backup/` | Backup scripts |
| `./secrets/restic_password.txt` | Restic password |

### Healthchecks.io Monitors

| Monitor | Expected Interval | Grace Period |
|---------|-------------------|--------------|
| `alt-backup-hourly` | 1 hour | 30 minutes |
| `alt-backup-daily` | 24 hours | 2 hours |
| `alt-backup-offsite` | 24 hours | 4 hours |

---

## Contact

For backup-related issues:
- Check this runbook first
- Review logs in `/backups/logs/`
- Check Grafana dashboards
- Escalate to platform team if unresolved
