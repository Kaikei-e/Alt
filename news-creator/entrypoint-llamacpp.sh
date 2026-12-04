#!/usr/bin/env bash
set -euo pipefail

for required_tool in curl sha256sum; do
  if ! command -v "$required_tool" >/dev/null 2>&1; then
    echo "Error: required tool '${required_tool}' not found in PATH" >&2
    exit 1
  fi
done

require_env() {
  local name="$1"
  if [ -z "${!name:-}" ]; then
    echo "Error: ${name} must be set and non-empty (no default)" >&2
    exit 1
  fi
}

require_positive_int() {
  local name="$1"
  local value="${!name}"
  if ! [[ "$value" =~ ^[1-9][0-9]*$ ]]; then
    echo "Error: ${name} must be a positive integer (got '${value}')" >&2
    exit 1
  fi
}

require_env LLM_NUM_CTX
require_env LLAMA_PARALLEL
require_env LLAMA_MODEL_ALIAS
require_positive_int LLM_NUM_CTX
require_positive_int LLAMA_PARALLEL

readonly MODEL_DIR="/models"
readonly GGUF_URL="https://huggingface.co/google/gemma-4-E4B-it-qat-q4_0-gguf/resolve/4b4a2c1d584be7264f87aac328a1bc739ce81b6c/gemma-4-E4B_q4_0-it.gguf"
readonly MTP_GGUF_URL="https://huggingface.co/ggml-org/gemma-4-E4B-it-GGUF/resolve/27cd6836f8e2a6e5e6b57ea0e77fa72490706985/mtp-gemma-4-E4B-it-Q4_0.gguf"
readonly GGUF_SHA256_EXPECTED="676c35070db6dbe52f93e9c864ee0fba4eddea94b9c875d9cb10daff453fbaee"
readonly MTP_SHA256_EXPECTED="d19a11e4fd5019967d9296f77f4d3e139c8903909f70c3a9cf009c9af4b9b88d"

readonly GGUF_FILE="${MODEL_DIR}/gemma-4-E4B_q4_0-it.gguf"
readonly MTP_GGUF_FILE="${MODEL_DIR}/mtp-gemma-4-E4B-it-Q4_0.gguf"

sha256_of() {
  local line
  line="$(sha256sum "$1")"
  printf '%s\n' "${line%% *}"
}

ensure_gguf() {
  local label="$1" url="$2" dest="$3" expected="$4"
  local part="${dest}.part"
  local actual

  if [ -f "$dest" ]; then
    actual="$(sha256_of "$dest")"
    if [ "$actual" = "$expected" ]; then
      echo "${label} already present with matching SHA256=${actual}; skipping download"
      return 0
    fi
    echo "Error: existing ${label} SHA256 mismatch (expected ${expected}, got ${actual}); removing file" >&2
    rm -f "$dest"
    return 1
  fi

  rm -f "$part"

  echo "Downloading ${label} from ${url}..."
  if ! curl -fSL --progress-bar -o "$part" "$url"; then
    echo "Error: failed to download ${label}" >&2
    rm -f "$part"
    return 1
  fi

  actual="$(sha256_of "$part")"
  echo "${label} SHA256=${actual}"
  if [ "$actual" != "$expected" ]; then
    echo "Error: ${label} SHA256 mismatch (expected ${expected}, got ${actual}); removing file" >&2
    rm -f "$part" "$dest"
    return 1
  fi

  mv -f "$part" "$dest"
  return 0
}

mkdir -p "$MODEL_DIR"
ensure_gguf "GGUF" "$GGUF_URL" "$GGUF_FILE" "$GGUF_SHA256_EXPECTED"
ensure_gguf "MTP draft" "$MTP_GGUF_URL" "$MTP_GGUF_FILE" "$MTP_SHA256_EXPECTED"

if command -v llama-server >/dev/null 2>&1; then
  LLAMA_SERVER_BIN="$(command -v llama-server)"
elif [ -x /app/llama-server ]; then
  LLAMA_SERVER_BIN="/app/llama-server"
else
  echo "Error: llama-server binary not found in PATH or /app/llama-server" >&2
  exit 1
fi

# Non-unified KV partitions --ctx-size evenly across --parallel slots, so scale by
# LLAMA_PARALLEL to give each slot exactly LLM_NUM_CTX tokens.
TOTAL_CTX_SIZE=$((LLM_NUM_CTX * LLAMA_PARALLEL))

# Fixed flags match the production Ollama baseline: f16 KV, flash-attn on, batch and ubatch 1024,
# draft-mtp n-max 4 (ADR-000981), host-RAM slot cache capped at 2048 MiB, and --reasoning on so
# thinking follows each request and defaults on, matching Ollama for Gemma 4.
argv=(
  "$LLAMA_SERVER_BIN"
  --model "$GGUF_FILE"
  --alias "$LLAMA_MODEL_ALIAS"
  --model-draft "$MTP_GGUF_FILE"
  --spec-type draft-mtp
  --spec-draft-n-max 4
  --ctx-size "$TOTAL_CTX_SIZE"
  --batch-size 1024
  --ubatch-size 1024
  --parallel "$LLAMA_PARALLEL"
  --no-kv-unified
  --cache-type-k f16
  --cache-type-v f16
  --flash-attn on
  -ngl all
  --cache-ram 2048
  --reasoning on
  --jinja
  --metrics
  --host 0.0.0.0
  --port 11435
)

echo "Starting llama-server: ${argv[*]}"
exec "${argv[@]}"
