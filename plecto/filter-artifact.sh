#!/usr/bin/env bash
# Verifies (docker, jq, wasmtime) or rebuilds and signs (plus cargo, wasm-tools) the artifact manifest.toml pins.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

layout=artifacts/stale-chunk-heal
image="$(sed -n 's/^ *image: \(ghcr\.io\/kaikei-e\/plecto:.*\)$/\1/p' ../compose/core.yaml)"

blob() { printf '%s/blobs/%s' "$layout" "${1/://}"; }

check() {
  docker run --rm -v "$PWD:/etc/plecto:ro" "$image" validate --resolve /etc/plecto/manifest.toml

  local manifest component decision
  manifest="$(blob "$(jq -r '.manifests[0].digest' "$layout/index.json")")"
  component="$(blob "$(jq -r '.layers[] | select(.mediaType == "application/wasm").digest' "$manifest")")"
  decision="$(wasmtime run --invoke 'on-request({method: "GET", path-with-query: "/", authority: "localhost", scheme: "https", headers: [
    {name: "X-Alt-User-Id", value: [49]}, {name: "x-internal-auth", value: [49]}, {name: "accept", value: [49]}]})' "$component")"

  if [[ "$decision" != *'remove-headers: ["X-Alt-User-Id", "x-internal-auth"]'* ]]; then
    echo "error: $component lets client-supplied x-alt-* / x-internal-* headers through (on-request: $decision)" >&2
    echo "Rebuild and re-sign it: plecto/filter-artifact.sh package <signing-key>" >&2
    return 1
  fi
  echo "ok: $component strips client-supplied x-alt-* / x-internal-* headers"
}

package() {
  local key work digest
  key="$(realpath -e "$1")"
  cargo build --locked --release --target wasm32-unknown-unknown --target-dir target
  work="$(mktemp -d "$PWD/target/filter-artifact.XXXXXX")"
  wasm-tools component new target/wasm32-unknown-unknown/release/alt_stale_chunk_heal_filter.wasm \
    -o "$work/filter.component.wasm"
  digest="$(docker run --rm --user "$(id -u):$(id -g)" -v "$work:/work" -v "$key:/signing-key:ro" "$image" \
    package /work/filter.component.wasm --key /signing-key --out /work/signed)"
  mv "$layout" "$work/previous"
  mv "$work/signed" "$layout"
  sed -i "s/^digest = .*/digest = \"$digest\"/" manifest.toml
  echo "pinned $digest (previous artifact kept in $work/previous)"
  check
}

case "${1:-}" in
  check) check ;;
  package) package "${2:?usage: filter-artifact.sh package <signing-key>}" ;;
  *)
    echo "usage: filter-artifact.sh check | package <signing-key>" >&2
    exit 2
    ;;
esac
