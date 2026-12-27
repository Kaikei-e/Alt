# Alt Platform Backup Scripts

Comprehensive backup system implementing 3-2-1 backup strategy for the Alt platform.

## Quick Start

The scripts run inside the `alt-backup` container. Before you start it, read "Turning the Schedule On" in `docs/runbooks/backup-restore.md`.

### 1. Initialize Restic Repository and Run the First Backup

```bash
# Generate Restic password
openssl rand -base64 32 > secrets/restic_password.txt

docker compose -f compose/compose.yaml -p alt --profile backup up -d --build restic-backup
docker exec alt-backup /scripts/backup-all.sh --init
```

### 2. Check the Backup

```bash
docker exec alt-backup restic snapshots
docker exec alt-backup restic check
```

## Scripts

| Script | Purpose |
|--------|---------|
| `backup-all.sh` | Master backup script for all databases and volumes |
| `sync-offsite.sh` | Sync to offsite backup server via Tailscale |
| `backup-metrics.sh` | Generate Prometheus-compatible metrics |
| `restore-verify.sh` | Restore verification (runs on the host, not scheduled by the container) |
| `healthcheck.sh` | Container healthcheck: unhealthy when no backup has succeeded for 3 hours |
| `crontab` | supercronic schedule for container-based scheduling |
| `alt-backup.env` | Shared environment configuration |

## Usage

### backup-all.sh

```bash
# Full backup
docker exec alt-backup /scripts/backup-all.sh

# Initialize repository (first run)
docker exec alt-backup /scripts/backup-all.sh --init

# PostgreSQL only (hourly; Meilisearch and ClickHouse belong to the daily run)
docker exec alt-backup /scripts/backup-all.sh --pg-only

# Volumes only
docker exec alt-backup /scripts/backup-all.sh --volumes-only

# With prune (remove old snapshots)
docker exec alt-backup /scripts/backup-all.sh --prune

# Verify after backup
docker exec alt-backup /scripts/backup-all.sh --verify

# Dry run
docker exec alt-backup /scripts/backup-all.sh --dry-run
```

### sync-offsite.sh

```bash
# Check connectivity
docker exec alt-backup /scripts/sync-offsite.sh --check-only

# Full sync
docker exec alt-backup /scripts/sync-offsite.sh

# With remote prune
docker exec alt-backup /scripts/sync-offsite.sh --prune-remote

# Verify remote
docker exec alt-backup /scripts/sync-offsite.sh --verify
```

### restore-verify.sh

```bash
# Full restore verification
./scripts/backup/restore-verify.sh

# Verify specific snapshot
./scripts/backup/restore-verify.sh --snapshot abc123

# Skip PostgreSQL verification
./scripts/backup/restore-verify.sh --skip-pg

# Dry run
./scripts/backup/restore-verify.sh --dry-run
```

## Installation

### Docker Compose Profile

Use the backup profile for container-based backups:

```bash
# Start backup container
docker compose -f compose/compose.yaml -p alt --profile backup up -d restic-backup

# Run backup inside container
docker exec alt-backup restic snapshots

# Interactive shell
docker exec -it alt-backup sh
```

## Configuration

### Environment Variables

| Variable | Description | Default |
|----------|-------------|---------|
| `RESTIC_REPOSITORY` | Restic repo path | `/backups/restic-repo` |
| `RESTIC_PASSWORD_FILE` | Password file | `/run/secrets/restic_password` |
| `BACKUP_DIR` | Base backup directory | `/backups` |
| `HEALTHCHECK_HOURLY_URL`, `HEALTHCHECK_DAILY_URL` | Healthchecks.io URLs of `--pg-only` runs and of all other runs | `HEALTHCHECK_URL` |
| `HEALTHCHECK_URL` | Healthchecks.io URL for both, when they are not separate | (none) |
| `TAILSCALE_HOST` | Offsite server | `backup-server` |
| `REMOTE_REPO` | Remote Restic repo | `sftp:${TAILSCALE_HOST}:/backups/alt/restic-repo` |
| `REMOTE_KEEP_DAILY` | Remote daily retention | `30` |
| `REMOTE_KEEP_WEEKLY` | Remote weekly retention | `12` |
| `REMOTE_KEEP_MONTHLY` | Remote monthly retention | `6` |

### Healthchecks.io Integration

Set up monitoring at https://healthchecks.io:

1. Create monitors for:
   - `alt-backup-hourly` (1 hour interval, 30 min grace)
   - `alt-backup-daily` (24 hour interval, 2 hour grace)
   - `alt-backup-offsite` (24 hour interval, 4 hour grace)

2. Add the URLs to the host's `.env`; compose ignores them in `alt-backup.env`. With one shared URL, an hourly success hides a failed daily run:
   ```bash
   HEALTHCHECK_HOURLY_URL="https://hc-ping.com/your-uuid"
   HEALTHCHECK_DAILY_URL="https://hc-ping.com/your-uuid"
   HEALTHCHECK_OFFSITE_URL="https://hc-ping.com/your-uuid"
   ```

## Monitoring

### Prometheus Metrics

The `backup-metrics.sh` script generates Prometheus-compatible metrics:

```bash
docker exec alt-backup /scripts/backup-metrics.sh
docker exec alt-backup cat /backups/metrics/backup_metrics.prom
```

Configure Prometheus to scrape via node_exporter textfile collector:
```yaml
# prometheus.yml
scrape_configs:
  - job_name: 'backup'
    static_configs:
      - targets: ['localhost:9100']
    metric_relabel_configs:
      - source_labels: [__name__]
        regex: 'backup_.*'
        action: keep
```

### Grafana Alerts

Grafana loads the rules from `observability/grafana/provisioning/alerting/backup-rules.yaml` when it starts. No import is needed.

## Retention Policy

| Tier | Location | Retention |
|------|----------|-----------|
| Warm (Restic, includes PostgreSQL dumps streamed as `postgres/<name>.dump`) | `/backups/restic-repo/` | 24 hourly, 7 daily, 4 weekly, 3 monthly |
| Cold (Offsite) | Remote server | 30 daily, 12 weekly, 6 monthly |

## Troubleshooting

See the full runbook at `docs/runbooks/backup-restore.md`.

### Common Issues

**Repository locked**:
```bash
docker exec alt-backup restic unlock
```

**Disk space full**:
```bash
# Emergency prune
docker exec alt-backup restic forget --keep-last 3 --prune
```

**Offsite unreachable**:
```bash
tailscale status
tailscale ping backup-server
docker exec alt-backup ssh backup-server 'echo OK'
```

## Security

- Restic repository is encrypted with the password in `secrets/restic_password.txt`
- The daily run includes `step_ca_data`, which holds the internal CA's private key and its password. Whoever has the repository and the Restic password can sign certificates for every service
- Store a copy of the password in a secure location (password manager, safe)
- Without the password, backups cannot be restored
- Offsite sync uses SSH key authentication over Tailscale VPN
