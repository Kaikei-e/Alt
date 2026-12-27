#!/usr/bin/env bash
# Single-command quick start for a clean checkout of Alt (ADR-001070 §1).
#
# Idempotent: safe to re-run after any failure. Each stage prints a single
# `==> step N/M: ...` header before running.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$REPO_ROOT"

readonly TOTAL_STEPS=9
readonly PROJECT="alt"
readonly ALPINE_IMAGE="alpine:3.21"
readonly GOLANG_IMAGE="golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1"
readonly MIN_COMPOSE_MAJOR=5
readonly MIN_COMPOSE_MINOR=4

GPU=""
DRY_RUN=0

usage() {
  cat <<'EOF'
Usage: ./quickstart.sh --gpu <cuda|vulkan> [--dry-run] [-h|--help]

Bootstraps and starts Alt on http://localhost/ from a fresh clone without
requiring a host Go toolchain or sudo (except one-time AppArmor profile
installation on Linux hosts with AppArmor enabled).

Required:
  --gpu <cuda|vulkan>  Select the inference GPU backend:
                         cuda   NVIDIA GPU with the NVIDIA Container Toolkit
                         vulkan Vulkan-capable GPU with /dev/dri available

Options:
  --dry-run            Print the commands that would run without executing them
  -h, --help           Show this help message and exit
EOF
}

step() {
  local num="$1"
  local msg="$2"
  printf '==> step %d/%d: %s\n' "$num" "$TOTAL_STEPS" "$msg"
}

print_cmd() {
  local arg
  printf '[dry-run]'
  for arg in "$@"; do
    if [[ "$arg" == *[[:space:]]* ]]; then
      printf " '%s'" "$arg"
    else
      printf ' %s' "$arg"
    fi
  done
  printf '\n'
}

run_cmd() {
  if [[ "$DRY_RUN" -eq 1 ]]; then
    print_cmd "$@"
    return 0
  fi
  "$@"
}

run_cmd_with_retry() {
  local -a waits=(10 30)
  local max_attempts=$(( ${#waits[@]} + 1 ))
  local attempt=1
  local rc=0

  while true; do
    if run_cmd "$@"; then
      return 0
    else
      rc=$?
    fi

    if (( attempt >= max_attempts )); then
      printf 'Error: command failed after %d attempts (exit %d): %s\n' \
        "$max_attempts" "$rc" "$*" >&2
      return "$rc"
    fi

    local wait_sec="${waits[attempt - 1]}"
    printf 'Warning: command failed (attempt %d/%d, exit %d); retrying in %ds...\n' \
      "$attempt" "$max_attempts" "$rc" "$wait_sec" >&2
    sleep "$wait_sec"
    attempt=$((attempt + 1))
  done
}

compose_version_ok() {
  local raw="$1"
  local min_major="${MIN_COMPOSE_MAJOR:-5}"
  local min_minor="${MIN_COMPOSE_MINOR:-4}"
  local clean major minor
  clean="${raw#Docker Compose version }"
  clean="${clean#v}"
  clean="${clean%%[-+]*}"
  if [[ ! "$clean" =~ ^([0-9]+)\.([0-9]+)(\.[0-9]+)?$ ]]; then
    return 1
  fi
  major="${BASH_REMATCH[1]}"
  minor="${BASH_REMATCH[2]}"
  if (( 10#$major > min_major )) || { (( 10#$major == min_major )) && (( 10#$minor >= min_minor )); }; then
    return 0
  fi
  return 1
}

altctl_needs_build() {
  if [[ ! -x "./bin/altctl" ]]; then
    return 0
  fi
  if [[ -n "$(find altctl -type f -newer ./bin/altctl -print -quit)" ]]; then
    return 0
  fi
  return 1
}

resolve_news_creator_image() {
  local images line
  images="$(docker compose --env-file .env -f compose/compose.yaml config --no-env-resolution --images news-creator 2>/dev/null)"
  while IFS= read -r line; do
    if [[ "$line" =~ alt-news-creator(:|@|$) ]]; then
      printf '%s\n' "$line"
      return 0
    fi
  done <<< "$images"
  return 1
}

parse_args() {
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --gpu)
        if [[ $# -lt 2 ]]; then
          echo "Error: --gpu requires a value (cuda or vulkan)." >&2
          usage >&2
          exit 2
        fi
        GPU="$2"
        shift 2
        ;;
      --gpu=*)
        GPU="${1#--gpu=}"
        shift
        ;;
      --dry-run)
        DRY_RUN=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        echo "Error: unknown argument: $1" >&2
        usage >&2
        exit 2
        ;;
    esac
  done

  if [[ -z "$GPU" ]]; then
    echo "Error: --gpu is required. Choose --gpu cuda (NVIDIA) or --gpu vulkan (AMD/Intel/Vulkan)." >&2
    usage >&2
    exit 2
  fi

  case "$GPU" in
    cuda|vulkan) ;;
    *)
      echo "Error: invalid --gpu value '$GPU'. Expected 'cuda' or 'vulkan'." >&2
      usage >&2
      exit 2
      ;;
  esac
}

preflight() {
  if [[ "$DRY_RUN" -eq 1 ]]; then
    print_cmd docker info
    print_cmd docker compose version --short
    if [[ "$GPU" == "cuda" ]]; then
      print_cmd docker info --format '{{json .Runtimes}}'
    else
      print_cmd test -d /dev/dri
    fi
    print_cmd docker run --rm --security-opt apparmor=alt-docker-postgres "$ALPINE_IMAGE" true
    return 0
  fi

  if ! command -v docker >/dev/null 2>&1; then
    echo "Error: docker is not installed or not on PATH." >&2
    exit 1
  fi

  if ! docker info >/dev/null 2>&1; then
    echo "Error: Docker daemon is not reachable. Ensure Docker is running and your user can access it." >&2
    exit 1
  fi

  local compose_ver
  compose_ver="$(docker compose version --short 2>/dev/null || true)"
  if [[ -z "$compose_ver" ]] || ! compose_version_ok "$compose_ver"; then
    echo "Error: Docker Compose >= 5.4.0 is required (ADR-000979); found: ${compose_ver:-none}." >&2
    exit 1
  fi

  if [[ "$GPU" == "cuda" ]]; then
    local runtimes
    runtimes="$(docker info --format '{{json .Runtimes}}' 2>/dev/null || true)"
    if ! printf '%s\n' "$runtimes" | grep -qi '"nvidia"'; then
      echo "Error: --gpu cuda requires the NVIDIA Container Toolkit runtime ('nvidia') registered in Docker." >&2
      exit 1
    fi
  else
    if [[ ! -d /dev/dri ]]; then
      echo "Error: --gpu vulkan requires /dev/dri to exist on the host." >&2
      exit 1
    fi
  fi

  if [[ -r /sys/module/apparmor/parameters/enabled ]] && [[ "$(cat /sys/module/apparmor/parameters/enabled)" == "Y" ]]; then
    if ! docker run --rm --security-opt apparmor=alt-docker-postgres "$ALPINE_IMAGE" true >/dev/null 2>&1; then
      echo "Error: AppArmor is enabled, but the alt-docker-postgres profile is not loaded." >&2
      echo "Install the profile once, then re-run this script:" >&2
      echo "sudo ./scripts/install-apparmor-profile.sh" >&2
      exit 1
    fi
  fi
}

build_altctl() {
  if [[ "$DRY_RUN" -eq 0 ]] && ! altctl_needs_build; then
    echo "altctl is up to date (./bin/altctl); skipping build."
    return 0
  fi

  local uid_gid
  uid_gid="$(id -u):$(id -g)"
  run_cmd mkdir -p "$PWD/bin"
  run_cmd docker run --rm \
    --user "$uid_gid" \
    -v "$PWD/altctl:/src:ro" \
    -v "$PWD/bin:/out" \
    -w /src \
    -e CGO_ENABLED=0 \
    -e HOME=/tmp \
    -e GOPATH=/tmp/go \
    -e GOCACHE=/tmp/go-build \
    "$GOLANG_IMAGE" \
    go build -o /out/altctl .
}

provision_streams_group() {
  local cmd
  # shellcheck disable=SC2016 # variables expand inside the redis-streams container
  cmd='REDISCLI_AUTH="$(cat /run/secrets/redis_streams_consumer_password)" || exit 1; export REDISCLI_AUTH; out="$(redis-cli --user streams_consumer XGROUP CREATE alt:events:articles search-indexer-group 0 MKSTREAM 2>&1)"; rc=$?; if [ "$rc" -eq 0 ]; then exit 0; fi; case "$out" in BUSYGROUP*) exit 0 ;; esac; printf "%s\n" "$out" >&2; exit "$rc"'
  run_cmd ./bin/altctl exec redis-streams -- sh -c "$cmd"
}

prepare_meilisearch() {
  local hybrid_embedder="${MEILI_HYBRID_EMBEDDER:-}"
  if [[ -z "${MEILI_HYBRID_EMBEDDER+set}" && -r .env ]]; then
    hybrid_embedder="$(sed -n 's/^MEILI_HYBRID_EMBEDDER=//p' .env | tail -n 1)"
  fi
  if [[ -z "$hybrid_embedder" ]]; then
    # A container from an earlier run would declare its embedder again on restart.
    run_cmd docker compose --env-file .env -f compose/compose.yaml stop search-indexer
  fi
  run_cmd ./bin/altctl exec meilisearch -- \
    sh -c "$(<scripts/quickstart-meilisearch-inner.sh)" sh "$hybrid_embedder"
}

seed_models() {
  run_cmd bash scripts/seed-llamacpp-models.sh --project "$PROJECT"
  run_cmd bash scripts/seed-embedder-model.sh --project "$PROJECT"
  run_cmd_with_retry docker compose --env-file .env -f compose/compose.yaml pull news-creator

  local news_creator_image
  if [[ "$DRY_RUN" -eq 1 ]]; then
    news_creator_image="<compose-resolved-news-creator-image>"
  else
    news_creator_image="$(resolve_news_creator_image)"
    if [[ -z "$news_creator_image" ]]; then
      echo "Error: failed to resolve the news-creator image from compose/compose.yaml." >&2
      exit 1
    fi
  fi

  run_cmd bash scripts/seed-reranker-model.sh --project "$PROJECT" --image "$news_creator_image"
}

effective_plecto_admin_port() {
  if [[ -n "${PLECTO_ADMIN_HOST_PORT:-}" ]]; then
    printf '%s\n' "$PLECTO_ADMIN_HOST_PORT"
    return 0
  fi
  if [[ ! -r .env ]]; then
    return 0
  fi

  local line found=""
  while IFS= read -r line || [[ -n "$line" ]]; do
    line="${line%$'\r'}"
    if [[ "$line" == PLECTO_ADMIN_HOST_PORT=* ]]; then
      found="${line#PLECTO_ADMIN_HOST_PORT=}"
    fi
  done < .env

  if [[ -n "$found" ]]; then
    printf '%s\n' "$found"
  fi
}

print_ready_summary() {
  local admin_port
  admin_port="$(effective_plecto_admin_port)"

  printf '\nAlt is ready at: http://localhost/\n\n'
  printf 'Verify the stack:\n'
  printf '  ./bin/altctl status\n'
  if [[ -n "$admin_port" ]]; then
    printf '  curl -fsS "http://localhost:%s/readyz"  # plecto-proxy (edge, PLECTO_ADMIN_HOST_PORT=%s)\n' \
      "$admin_port" "$admin_port"
  else
    cat <<'EOF'
  curl -fsS "http://localhost:${PLECTO_ADMIN_HOST_PORT:-8080}/readyz"  # plecto-proxy (edge)
EOF
  fi
  printf '  curl -fsS http://localhost:9000/v1/health                            # alt-backend\n'
  printf '  curl -fsS http://localhost:9250/health                               # alt-butterfly-facade\n'
  printf '  curl -fsS http://localhost:7700/health                               # Meilisearch\n'
}

main() {
  parse_args "$@"

  step 1 "Preflight checks (Docker, Compose >= 5.4.0, GPU=${GPU}, AppArmor)"
  preflight

  step 2 "Build ./bin/altctl in container (${GOLANG_IMAGE})"
  build_altctl

  step 3 "Initialize .env, secrets/, and .alt-data/ (--gpu ${GPU}, --open-registration, --sync-env)"
  run_cmd ./bin/altctl init --gpu "$GPU" --open-registration --sync-env

  step 4 "Start internal PKI and bootstrap per-service provisioners"
  run_cmd ./bin/altctl up pki
  run_cmd bash pki-agent/scripts/bootstrap-pki-provisioner.sh

  step 5 "Start Redis Streams and create search-indexer consumer group"
  run_cmd ./bin/altctl up mq
  provision_streams_group

  step 6 "Start databases and register the Meilisearch search key"
  run_cmd ./bin/altctl up db
  prepare_meilisearch

  step 7 "Seed llama.cpp, embedding and reranker model volumes"
  seed_models

  step 8 "Start core, workers, bff, and ai stacks"
  run_cmd ./bin/altctl up core workers bff ai

  step 9 "Ready"
  print_ready_summary
}

main "$@"
