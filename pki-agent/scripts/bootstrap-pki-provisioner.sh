#!/bin/bash
# Idempotent setup for *subject-scoped* JWK provisioners and the
# authority-level X.509 CN allowlist in step-ca.
#
# Wave 4 / F-001: one JWK provisioner per CERT_SUBJECT. Do not add a single
# shared JWK named for every sidecar. Do not use the CA root password as a
# workload provisioner password.
#
# Admin/root material stays here (bootstrap host + step-ca container). Workloads
# receive only their own `pki-agent-<subject>-jwk` secret.
#
# The shared historical JWK, if already present, is left in place so current
# compose sidecars keep working until cutover. This script never creates it.
#
# Usage: bash pki-agent/scripts/bootstrap-pki-provisioner.sh
#
# Secret files (gitignored under secrets/ [0750], created 0644 for nonroot containers):
#   secrets/pki-agent-<subject>-jwk.txt
# In-container (compose cutover):
#   /run/secrets/pki-agent-<subject>-jwk

set -euo pipefail

STEP_CA="${STEP_CA:-alt-step-ca-1}"
CA_CONFIG=/home/step/config/ca.json
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
SECRET_DIR="${PKI_PROVISIONER_SECRET_DIR:-$(cd "${SCRIPT_DIR}/../../secrets" && pwd)}"

# Explicit leaf lifetime claims (equal to the step-ca global defaults).
LEAF_DEFAULT_DUR=24h
LEAF_MAX_DUR=24h

SUBJECTS=(
  alt-backend
  # Split out of alt-backend: alt-harvester is an mTLS *client* (outbox-worker
  # -> rag-orchestrator, all jobs -> alt-data-hub:9443), alt-data-hub is the
  # mTLS-only data plane server. Both enroll in-process (Wave 4 first Go
  # cohort). A leftover pki-agent sidecar on the same cert volume is a dual
  # writer and is forbidden.
  alt-harvester
  alt-data-hub
  # The fourth binary of the same module: the Web Push dispatcher, an mTLS
  # client of alt-data-hub. Same sidecar shape, same hard dependency on a
  # signed leaf — di.newDataHubClient is fail-closed and panics on a missing
  # cert, so an unlisted CN here is a crash loop, not a degraded mode.
  alt-notifier
  alt-butterfly-facade
  auth-hub
  pre-processor
  search-indexer
  tag-generator
  recap-worker
  acolyte-orchestrator
  recap-subworker
  news-creator
  rag-orchestrator
  tts-speaker
  knowledge-sovereign
  recap-evaluator
  mq-hub
  localhost
)

provisioner_name_for() {
  printf 'pki-agent-%s' "$1"
}

host_password_file_for() {
  printf '%s/pki-agent-%s-jwk.txt' "$SECRET_DIR" "$1"
}

# jq array literal for SUBJECTS (allowlist includes localhost; provisioners do not)
build_subjects_json() {
  printf '['
  local first=1
  for s in "${SUBJECTS[@]}"; do
    if [ $first -eq 1 ]; then first=0; else printf ','; fi
    printf '"%s"' "$s"
  done
  printf ']'
}

# Created with umask 0022 / chmod 0644 so nonroot containers (uid 65532/1000/
# 999/65533) can read the bind-mounted /run/secrets file; when creating the
# secret directory, set it to 0750 so other host users cannot traverse it
# (same contract as altctl init and docs/runbooks/pki-agent-recovery.md).
# Existing files keep their operator-set modes; existing directories are
# tightened with g-w,o-rwx so stricter modes such as 0700 are never loosened.
ensure_host_password_file() {
  local path="$1"
  local dir
  dir="$(dirname "$path")"
  if [ -d "$dir" ]; then
    chmod g-w,o-rwx "$dir"
  fi
  if [ -s "$path" ]; then
    return 0
  fi
  if [ ! -d "$dir" ]; then
    mkdir -p "$dir"
    chmod 0750 "$dir"
  fi
  # Do not print the bytes. /dev/urandom keeps this off openssl's CLI args.
  (
    umask 0022
    head -c 32 /dev/urandom | base64 > "$path"
  )
  chmod 0644 "$path"
}

copy_password_into_ca() {
  local host_file="$1"
  local container_file="$2"
  # stdin is the secret; it is not echoed.
  docker exec -i -u 0 "$STEP_CA" sh -c "cat > '$container_file' && chmod 400 '$container_file'" < "$host_file"
}

# Prints the X.509 template that pins one provisioner to one subject.
render_x509_template() {
  local subject="$1"
  if [ "$subject" = "localhost" ]; then
    cat <<EOF
{
  "subject": {
    "commonName": "localhost"
  },
  "sans": [{"type": "dns", "value": "localhost"}],
  "keyUsage": ["digitalSignature", "keyEncipherment"],
  "extKeyUsage": ["serverAuth", "clientAuth"]
}
{{- if ne .Token.sub "localhost" }}
  {{ fail "Invalid OTT claims: sub mismatch" }}
{{- end }}
{{- if gt (len .Token.sans) 1 }}
  {{ fail "Invalid OTT claims: duplicates or too many SANs" }}
{{- end }}
{{- range .Token.sans }}
  {{- if ne . "localhost" }}
    {{ fail "Invalid OTT claims: unapproved SAN" }}
  {{- end }}
{{- end }}
{{- if ne .Insecure.CR.Subject.CommonName "localhost" }}
  {{ fail "Invalid CSR CommonName" }}
{{- end }}
{{- if gt (len .Insecure.CR.DNSNames) 1 }}
  {{ fail "Invalid CSR DNSNames: duplicates or too many SANs" }}
{{- end }}
{{- range .Insecure.CR.DNSNames }}
  {{- if ne . "localhost" }}
    {{ fail "Invalid CSR DNSNames: unapproved SAN" }}
  {{- end }}
{{- end }}
{{- \$has_subject := false }}
{{- range .Insecure.CR.DNSNames }}
  {{- if eq . "localhost" }}{{ \$has_subject = true }}{{ end }}
{{- end }}
{{- if not \$has_subject }}
  {{ fail "Invalid CSR DNSNames: missing subject" }}
{{- end }}
{{- if or .Insecure.CR.IPAddresses .Insecure.CR.URIs .Insecure.CR.EmailAddresses }}
  {{ fail "No extra SAN types allowed" }}
{{- end }}
EOF
  else
    cat <<EOF
{
  "subject": {
    "commonName": "${subject}"
  },
  "sans": [{"type": "dns", "value": "${subject}"}, {"type": "dns", "value": "localhost"}],
  "keyUsage": ["digitalSignature", "keyEncipherment"],
  "extKeyUsage": ["serverAuth", "clientAuth"]
}
{{- if ne .Token.sub "${subject}" }}
  {{ fail "Invalid OTT claims: sub mismatch" }}
{{- end }}
{{- if gt (len .Token.sans) 2 }}
  {{ fail "Invalid OTT claims: duplicates or too many SANs" }}
{{- end }}
{{- if and (eq (len .Token.sans) 2) (eq (index .Token.sans 0) (index .Token.sans 1)) }}
  {{ fail "Invalid OTT claims: duplicate SAN" }}
{{- end }}
{{- range .Token.sans }}
  {{- if and (ne . "${subject}") (ne . "localhost") }}
    {{ fail "Invalid OTT claims: unapproved SAN" }}
  {{- end }}
{{- end }}
{{- if ne .Insecure.CR.Subject.CommonName "${subject}" }}
  {{ fail "Invalid CSR CommonName" }}
{{- end }}
{{- if gt (len .Insecure.CR.DNSNames) 2 }}
  {{ fail "Invalid CSR DNSNames: duplicates or too many SANs" }}
{{- end }}
{{- if and (eq (len .Insecure.CR.DNSNames) 2) (eq (index .Insecure.CR.DNSNames 0) (index .Insecure.CR.DNSNames 1)) }}
  {{ fail "Invalid CSR DNSNames: duplicate SAN" }}
{{- end }}
{{- range .Insecure.CR.DNSNames }}
  {{- if and (ne . "${subject}") (ne . "localhost") }}
    {{ fail "Invalid CSR DNSNames: unapproved SAN" }}
  {{- end }}
{{- end }}
{{- \$has_subject := false }}
{{- range .Insecure.CR.DNSNames }}
  {{- if eq . "${subject}" }}{{ \$has_subject = true }}{{ end }}
{{- end }}
{{- if not \$has_subject }}
  {{ fail "Invalid CSR DNSNames: missing subject" }}
{{- end }}
{{- if or .Insecure.CR.IPAddresses .Insecure.CR.URIs .Insecure.CR.EmailAddresses }}
  {{ fail "No extra SAN types allowed" }}
{{- end }}
EOF
  fi
}

# Streams the template into step-ca like the password: the template decides
# which SANs the provisioner may sign, and a fixed host path under /tmp could
# be pre-created or symlinked by another local user before it is copied in.
copy_template_into_ca() {
  local subject="$1"
  local container_file="$2"
  render_x509_template "$subject" | docker exec -i -u 0 "$STEP_CA" sh -c "umask 077 && cat > '$container_file'"
}

# Passive revocation (renewal of a revoked serial is refused) needs the
# certificate database; without it `step ca revoke` has nothing to record into.
check_certificate_database() {
  if ! docker exec -u 0 "$STEP_CA" jq -e '.db.type' "$CA_CONFIG" >/dev/null 2>&1; then
    echo "ERROR: ${CA_CONFIG} has no db section; revocation cannot be recorded." >&2
    return 1
  fi
}

if ! docker ps --format '{{.Names}}' | grep -q "^${STEP_CA}$"; then
  echo "ERROR: ${STEP_CA} is not running. Start with 'docker compose up -d step-ca' first." >&2
  exit 1
fi

echo "==> ensuring jq is available inside ${STEP_CA}..."
docker exec -u 0 "$STEP_CA" sh -c 'command -v jq >/dev/null || apk add --no-cache jq' >/dev/null

check_certificate_database

echo "==> adding per-subject JWK provisioners (offline, --ca-config)..."
PROVISIONER_ADDED=0
if [ ! -d "$SECRET_DIR" ]; then
  mkdir -p "$SECRET_DIR"
  chmod 0750 "$SECRET_DIR"
else
  chmod g-w,o-rwx "$SECRET_DIR"
fi
for subject in "${SUBJECTS[@]}"; do
  if [ "$subject" = "localhost" ]; then
    echo "==> skip provisioner for allowlist-only name localhost"
    continue
  fi
  name="$(provisioner_name_for "$subject")"
  host_pw="$(host_password_file_for "$subject")"
  container_pw="/tmp/${name}.pw"
  ensure_host_password_file "$host_pw"
  container_tpl="/tmp/${name}.tpl"

  copy_template_into_ca "$subject" "$container_tpl"

  if docker exec -u 0 "$STEP_CA" jq -e --arg n "$name" --rawfile desired "$container_tpl" '
    ([.authority.provisioners[]? | select(.name==$n and .type=="JWK")] as $p |
     ($p|length)==1 and $p[0].options.x509.template==$desired and (($p[0].options.x509.templateFile//"")=="") and
     ($p[0].claims.defaultTLSCertDuration|IN("'"$LEAF_DEFAULT_DUR"'","'"$LEAF_DEFAULT_DUR"'0m0s")) and
     ($p[0].claims.maxTLSCertDuration|IN("'"$LEAF_MAX_DUR"'","'"$LEAF_MAX_DUR"'0m0s")))
  ' "$CA_CONFIG" >/dev/null 2>&1; then
    echo "    provisioner ${name} already up to date"
  elif docker exec -u 0 "$STEP_CA" jq -e --arg n "$name" '.authority.provisioners[]? | select(.name==$n and .type=="JWK")' "$CA_CONFIG" >/dev/null 2>&1; then
    echo "    updating provisioner ${name} with template"
    docker exec -u 0 "$STEP_CA" step ca provisioner update "$name" \
      --x509-template "$container_tpl" \
      --x509-default-dur "$LEAF_DEFAULT_DUR" \
      --x509-max-dur "$LEAF_MAX_DUR" \
      --ca-config "$CA_CONFIG"
    PROVISIONER_ADDED=1
  else
    echo "    adding provisioner ${name}"
    copy_password_into_ca "$host_pw" "$container_pw"
    docker exec -u 0 "$STEP_CA" step ca provisioner add "$name" \
      --type JWK \
      --create \
      --password-file "$container_pw" \
      --ca-config "$CA_CONFIG"
    docker exec -u 0 "$STEP_CA" step ca provisioner update "$name" \
      --x509-template "$container_tpl" \
      --x509-default-dur "$LEAF_DEFAULT_DUR" \
      --x509-max-dur "$LEAF_MAX_DUR" \
      --ca-config "$CA_CONFIG"
    docker exec -u 0 "$STEP_CA" rm -f "$container_pw"
    PROVISIONER_ADDED=1
  fi
  docker exec -u 0 "$STEP_CA" rm -f "$container_tpl"
done

echo "==> checking authority.policy state..."
EXPECTED_POLICY=$(build_subjects_json)
POLICY_UPDATED=0
if docker exec -u 0 "$STEP_CA" jq -e --argjson expected "$EXPECTED_POLICY" '
  ((.authority.policy.x509.allow.cn // [] | sort) == ($expected | sort)) and
  ((.authority.policy.x509.allow.dns // [] | sort) == ($expected | sort)) and
  (.authority.policy.x509.allowWildcardNames == false)
' "$CA_CONFIG" >/dev/null 2>&1; then
  echo "    authority.policy.x509 already matches expected allowlist."
else
  echo "==> injecting authority-level X.509 CN/DNS allowlist..."
  docker exec -u 0 "$STEP_CA" sh -c "
    jq --argjson expected '$EXPECTED_POLICY' '
      .authority.policy = (.authority.policy // {}) |
      .authority.policy.x509 = (.authority.policy.x509 // {}) |
      .authority.policy.x509.allow = (.authority.policy.x509.allow // {}) |
      .authority.policy.x509.allow.dns = \$expected |
      .authority.policy.x509.allow.cn = \$expected |
      .authority.policy.x509.allowWildcardNames = false
    ' $CA_CONFIG > /tmp/ca.json.new && mv /tmp/ca.json.new $CA_CONFIG && chown step:step $CA_CONFIG
  "
  POLICY_UPDATED=1
fi

if [ "$PROVISIONER_ADDED" -eq 1 ] || [ "$POLICY_UPDATED" -eq 1 ]; then
  echo "==> sending SIGHUP to step-ca to reload config..."
  docker kill -s SIGHUP "$STEP_CA" >/dev/null
  sleep 2
  echo "    reload sent. Verify with: docker compose logs step-ca --tail 5"
else
  echo "==> nothing to do (already idempotent)."
fi

echo
echo "==> verification run..."
bash "${SCRIPT_DIR}/verify-cn-allowlist.sh"
