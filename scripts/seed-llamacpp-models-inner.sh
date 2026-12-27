#!/bin/sh
set -eu

MODELS_DIR="${MODELS_DIR:-/models}"
SOURCE_DIR="${SOURCE_DIR:-/source}"
MAX_ATTEMPTS="${SEED_MAX_ATTEMPTS:-5}"
RETRY_BASE_WAIT="${SEED_RETRY_BASE_WAIT:-5}"
WGET_TIMEOUT="${SEED_WGET_TIMEOUT:-60}"

seed() {
  name="$1"
  url="$2"
  expected="$3"
  dest="${MODELS_DIR}/${name}"
  if [ -f "$dest" ] && [ "$(sha256sum "$dest" | cut -d" " -f1)" = "$expected" ]; then
    echo "${name}: already present with matching sha256"
    return 0
  fi

  part="${dest}.part"
  if [ -f "${SOURCE_DIR}/${name}" ]; then
    rm -f "$part"
    echo "${name}: copying from the source volume"
    cp "${SOURCE_DIR}/${name}" "$part"
    actual="$(sha256sum "$part" | cut -d" " -f1)"
    if [ "$actual" != "$expected" ]; then
      echo "Error: ${name} sha256 mismatch (expected ${expected}, got ${actual})" >&2
      rm -f "$part"
      return 1
    fi
    mv -f "$part" "$dest"
    echo "${name}: sha256 verified"
    return 0
  fi

  attempt=1
  wait_sec="$RETRY_BASE_WAIT"
  while [ "$attempt" -le "$MAX_ATTEMPTS" ]; do
    echo "${name}: downloading (attempt ${attempt}/${MAX_ATTEMPTS})"
    rc=0
    err="$(wget -q -c -T "$WGET_TIMEOUT" -O "$part" "$url" 2>&1)" || rc=$?

    if [ "$rc" -eq 0 ]; then
      actual="$(sha256sum "$part" | cut -d" " -f1)"
      if [ "$actual" = "$expected" ]; then
        mv -f "$part" "$dest"
        echo "${name}: sha256 verified"
        return 0
      fi
      printf '%s: attempt %s/%s failed: sha256 mismatch (expected %s, got %s)\n' \
        "$name" "$attempt" "$MAX_ATTEMPTS" "$expected" "$actual" >&2
      rm -f "$part"
    else
      case "$err" in
        *416*)
          # A complete .part from a previous interrupted run can trigger HTTP 416 on resume.
          if [ -f "$part" ]; then
            actual="$(sha256sum "$part" | cut -d" " -f1)"
            if [ "$actual" = "$expected" ]; then
              mv -f "$part" "$dest"
              echo "${name}: sha256 verified"
              return 0
            fi
          fi
          printf '%s: attempt %s/%s failed: HTTP 416 with mismatched partial file; resetting download\n' \
            "$name" "$attempt" "$MAX_ATTEMPTS" >&2
          rm -f "$part"
          ;;
        *)
          printf '%s: attempt %s/%s failed (wget exit %s%s)\n' \
            "$name" "$attempt" "$MAX_ATTEMPTS" "$rc" "${err:+: ${err}}" >&2
          ;;
      esac
    fi

    if [ "$attempt" -lt "$MAX_ATTEMPTS" ] && [ "$wait_sec" -gt 0 ]; then
      sleep "$wait_sec"
      wait_sec=$((wait_sec * 2))
    fi
    attempt=$((attempt + 1))
  done

  echo "Error: ${name}: download failed after ${MAX_ATTEMPTS} attempts" >&2
  return 1
}

if [ "$#" -eq 0 ]; then
  seed gemma-4-E4B_q4_0-it.gguf "$GGUF_URL" "$GGUF_SHA256_EXPECTED"
  seed mtp-gemma-4-E4B-it-Q4_0.gguf "$MTP_GGUF_URL" "$MTP_SHA256_EXPECTED"
fi
# scripts/seed-embedder-model.sh passes name, url, sha256 triples.
while [ "$#" -gt 0 ]; do
  seed "$1" "$2" "$3"
  shift 3
done
