#!/usr/bin/env bash
# Filter-behaviour tests for scripts/pact-check.sh.
#
# The script now supports three additive flags on top of the existing
# --services CSV filter:
#
#   --role consumer|provider   tighten matching to labels of that role
#   --dry-run                  print "WOULD RUN: <label>" per step, no exec
#   --publish-manual-verifications  run the bridging-evidence producers and
#                              the manual-verification block, nothing else
#
# The matrix-per-service refactor in alt-deploy depends on these
# semantics: each matrix leg must invoke pact-check.sh with its own
# service + role and see only its own step(s) run, with no accidental
# substring collisions (e.g. "search-indexer" filter pulling in
# "Go: mq-hub provider (search-indexer message pact)").

set -euo pipefail

SCRIPT="$(cd "$(dirname "$0")"/.. && pwd)/pact-check.sh"
TESTS=0
FAILS=0

assert_contains() {
  local output="$1" needle="$2" desc="$3"
  TESTS=$((TESTS + 1))
  if grep -qF -- "$needle" <<<"$output"; then
    echo "  PASS: $desc"
  else
    echo "  FAIL: $desc"
    echo "    expected output to contain: $needle"
    FAILS=$((FAILS + 1))
  fi
}

assert_not_contains() {
  local output="$1" needle="$2" desc="$3"
  TESTS=$((TESTS + 1))
  if grep -qF -- "$needle" <<<"$output"; then
    echo "  FAIL: $desc"
    echo "    expected output NOT to contain: $needle"
    FAILS=$((FAILS + 1))
  else
    echo "  PASS: $desc"
  fi
}

run_script() {
  # Invoke pact-check.sh from the repo root so $REPO_ROOT resolves.
  # Errors inside the script bubble up via stdout+stderr combined.
  (cd "$(dirname "$SCRIPT")/.." && "$SCRIPT" "$@") 2>&1 || true
}

# Same, but keeps the exit status. Assigns OUT/RC in the caller's shell
# rather than returning the output, because a command substitution would
# run the assignment in a subshell and lose RC.
OUT=""
RC=0
run_script_rc() {
  set +e
  OUT=$( (cd "$(dirname "$SCRIPT")/.." && "$SCRIPT" "$@") 2>&1 )
  RC=$?
  set -e
}

assert_rc_nonzero() {
  local desc="$1"
  TESTS=$((TESTS + 1))
  if [[ "$RC" -ne 0 ]]; then
    echo "  PASS: $desc"
  else
    echo "  FAIL: $desc"
    echo "    expected a non-zero exit, got 0"
    FAILS=$((FAILS + 1))
  fi
}

# --- search-indexer provider leg ---
echo "== --services search-indexer --role provider (dry-run) =="
out=$(run_script --dry-run --publish-only --services search-indexer --role provider)
assert_contains "$out" "WOULD RUN: Go: search-indexer provider" \
  "search-indexer provider leg runs its own step"
assert_not_contains "$out" "WOULD RUN: Go: mq-hub provider (search-indexer message pact)" \
  "search-indexer filter must not drag in mq-hub's message-pact provider step"
assert_not_contains "$out" "WOULD RUN: Go: search-indexer consumer" \
  "role=provider excludes the consumer step"
assert_not_contains "$out" "WOULD RUN: Rust: recap-worker" \
  "role=provider + service=search-indexer excludes unrelated recap-worker"

# --- recap-worker consumer leg (Rust) ---
echo "== --services recap-worker --role consumer (dry-run) =="
out=$(run_script --dry-run --publish-only --services recap-worker --role consumer)
assert_contains "$out" "WOULD RUN: Rust: recap-worker consumer" \
  "recap-worker consumer leg runs its own step"
assert_not_contains "$out" "WOULD RUN: Rust: recap-worker provider" \
  "role=consumer excludes the provider step"
assert_not_contains "$out" "WOULD RUN: Go: " \
  "recap-worker filter does not run any Go step"

# --- mq-hub provider leg: must include the message-pact step ---
echo "== --services mq-hub --role provider (dry-run) =="
out=$(run_script --dry-run --publish-only --services mq-hub --role provider)
assert_contains "$out" "WOULD RUN: Go: mq-hub provider" \
  "mq-hub provider leg runs the message-pact step"
assert_not_contains "$out" "WOULD RUN: Go: search-indexer provider" \
  "mq-hub provider leg does not accidentally run search-indexer provider"

# --- a filter that matches no step is a wiring gap, not a pass ---
#
# alt-deploy derives its (service, role) legs from PACTICIPANT_ROLES, so every
# pair it can emit must select at least one step here. When a pacticipant
# loses its last contract — as auth-hub did when the kratos pact was deleted —
# the leg would otherwise run nothing, write "pass" to its status file, and
# turn the matrix green having verified nothing. Failing loudly is what makes
# a stale PACTICIPANT_ROLES entry visible instead of silently harmless.
echo "== --services auth-hub --role consumer (dry-run): selects nothing =="
run_script_rc --dry-run --publish-only --services auth-hub --role consumer
assert_rc_nonzero "a filter that selects no step must not report success"
assert_contains "$OUT" "matched no step" \
  "the failure names the filter that selected nothing"
assert_not_contains "$OUT" "All contract checks passed." \
  "a run that executed nothing must not claim every check passed"

# kratos is no longer a pacticipant at all: Ory neither reads nor answers this
# repo's pacts, so the pair could only ever replay a pinned image against
# itself. auth-hub's assumptions about /sessions/whoami live in httptest cases
# instead. Nothing in the registry may resurrect a step for it.
echo "== --services kratos --role provider (dry-run) =="
run_script_rc --dry-run --publish-only --services kratos --role provider
assert_not_contains "$OUT" "WOULD RUN:" \
  "kratos matches no step: it is not a pacticipant"
assert_rc_nonzero "an unknown pacticipant is a gap, not an empty success"

# --- publish-manual-verifications runs the evidence producers + manual block ---
#
# The bridging block may only publish a verification record for a row whose
# verifier left evidence during this same invocation, so the dedicated leg
# has to run those verifiers. Everything else still stays out.
echo "== --publish-manual-verifications (dry-run, default filter) =="
out=$(run_script --dry-run --publish-only --publish-manual-verifications)
assert_contains "$out" "WOULD RUN: Rust: recap-worker provider" \
  "manual-verification subcommand runs the step that produces bridging evidence"
assert_not_contains "$out" "WOULD RUN: Go: alt-backend consumer" \
  "manual-verification subcommand does not run unit pact steps"
assert_not_contains "$out" "WOULD RUN: Python: news-creator provider" \
  "manual-verification subcommand does not run provider verifications that produce no evidence"

if command -v ansible-playbook >/dev/null 2>&1; then
  assert_contains "$out" "WOULD POST MANUAL VERIFICATION:" \
    "manual-verification subcommand announces the bridging records"
  assert_contains "$out" "[evidence: MISSING]" \
    "dry run reports the evidence verdict rather than assuming success"
  # A dry run announces the plan without running any verifier, so every row
  # legitimately reports MISSING here. What that makes checkable is the
  # naming behaviour: a row with no evidence must appear by name with its
  # reason, never be dropped from the plan.
  assert_contains "$out" "NO EVIDENCE: search-indexer -> recap-worker" \
    "a row whose verifier did not run is named, not silently skipped"
  # The two rows that could not produce evidence are gone, not exempted:
  # the inverted tag-generator pact was replaced by a verified one, and
  # kratos was dropped as a pacticipant.
  assert_not_contains "$out" "tag-generator" \
    "the inverted tag-generator row is gone from the registry"
  assert_not_contains "$out" "kratos" \
    "kratos is gone from the registry"
else
  echo "  SKIP: ansible-playbook missing — bridging-plan assertions not run"
fi

# --- --skip-manual-bridge: opt out of the broker-side bridging block ---
# The deploy matrix runs ~20 publish legs per release and every one of them
# used to replay the whole bridging playbook, which a dedicated pact-manual
# leg already runs once. Opting out has to be explicit: inferring it from
# "a filter is set" would silently defang verify-pact-on-demand.yaml, which
# invokes --services without --role and depends on the bridge running.
echo "== --skip-manual-bridge (dry-run) =="
out=$(run_script --dry-run --publish-only --services alt-backend --role consumer --skip-manual-bridge)
assert_not_contains "$out" "Publishing Manual Verifications to Broker" \
  "--skip-manual-bridge suppresses the broker-side bridging block"
assert_contains "$out" "WOULD RUN: Go: alt-backend consumer" \
  "--skip-manual-bridge leaves the leg's own steps alone"

echo "== filtered leg without --skip-manual-bridge still bridges =="
out=$(run_script --dry-run --publish-only --services recap-worker)
assert_contains "$out" "Publishing Manual Verifications to Broker" \
  "a --services-only leg still bridges when the flag is absent"

echo "== --publish-manual-verifications ignores --skip-manual-bridge =="
out=$(run_script --dry-run --publish-only --publish-manual-verifications --skip-manual-bridge)
assert_contains "$out" "Publishing Manual Verifications to Broker" \
  "the dedicated bridging leg bridges even if the flag is passed"

# --- backward compat: --role omitted keeps the current substring behavior ---
echo "== --services alt-backend (no --role, backward compat) =="
out=$(run_script --dry-run --publish-only --services alt-backend)
assert_contains "$out" "WOULD RUN: Go: alt-backend consumer" \
  "no role: alt-backend matches consumer"
assert_contains "$out" "WOULD RUN: Go: alt-backend provider" \
  "no role: alt-backend matches provider"

# --- unfiltered dry-run visits every step ---
echo "== unfiltered (dry-run) =="
out=$(run_script --dry-run --publish-only)
assert_contains "$out" "WOULD RUN: Go: alt-backend consumer" "all-in: alt-backend consumer"
assert_contains "$out" "WOULD RUN: Rust: recap-worker consumer" "all-in: recap-worker consumer"
assert_contains "$out" "WOULD RUN: Python: recap-evaluator consumer" "all-in: recap-evaluator consumer"
assert_contains "$out" "WOULD RUN: Python: news-creator provider" "all-in: news-creator provider"

# --- publish filter: consumer leg owns only its own pacts ---
#
# The publish loop must be scoped to pact files whose .consumer.name matches
# the --services filter. Without this, parallel matrix legs all publish the
# full pact set, causing HTTP 409 Conflict on the Pact Broker when the same
# consumer_version gets two slightly-different bodies in a race.
# See docs/adr/.../pact-broker-409-remediation.md for background.
echo "== publish filter: recap-worker consumer leg (dry-run) =="
out=$(run_script --dry-run --publish-only --services recap-worker --role consumer)
assert_contains "$out" "WOULD PUBLISH: consumer=recap-worker" \
  "recap-worker consumer leg publishes its own pacts"
assert_not_contains "$out" "WOULD PUBLISH: consumer=recap-evaluator" \
  "recap-worker consumer leg must NOT publish recap-evaluator pacts (different owner)"
assert_not_contains "$out" "WOULD PUBLISH: consumer=alt-backend" \
  "recap-worker consumer leg must NOT publish alt-backend pacts"
assert_not_contains "$out" "WOULD PUBLISH: consumer=rag-orchestrator" \
  "recap-worker consumer leg must NOT publish rag-orchestrator pacts"

echo "== publish filter: alt-backend consumer leg (dry-run) =="
out=$(run_script --dry-run --publish-only --services alt-backend --role consumer)
assert_contains "$out" "WOULD PUBLISH: consumer=alt-backend" \
  "alt-backend consumer leg publishes its own pacts"
assert_not_contains "$out" "WOULD PUBLISH: consumer=rag-orchestrator" \
  "alt-backend consumer leg must NOT publish rag-orchestrator pacts"
assert_not_contains "$out" "WOULD PUBLISH: consumer=recap-worker" \
  "alt-backend consumer leg must NOT publish recap-worker pacts"

echo "== publish filter: provider leg skips publish entirely (dry-run) =="
out=$(run_script --dry-run --publish-only --services recap-worker --role provider)
assert_not_contains "$out" "WOULD PUBLISH:" \
  "provider leg must not publish any pact files (providers don't generate pacts)"

echo "== publish filter: unfiltered publishes every pact (dry-run) =="
out=$(run_script --dry-run --publish-only)
assert_contains "$out" "WOULD PUBLISH: consumer=alt-backend" \
  "unfiltered: alt-backend pacts are published"
assert_contains "$out" "WOULD PUBLISH: consumer=recap-worker" \
  "unfiltered: recap-worker pacts are published"
assert_contains "$out" "WOULD PUBLISH: consumer=recap-evaluator" \
  "unfiltered: recap-evaluator pacts are published"
assert_contains "$out" "WOULD PUBLISH: consumer=rag-orchestrator" \
  "unfiltered: rag-orchestrator pacts are published"

# --- cross-repo assumption: alt-data-hub verifications ride alt-backend's leg ---
#
# alt-deploy's release-deploy.yaml has no PACTICIPANT_ROLES entry for
# alt-data-hub and says why: "its verifications are published by alt-backend's
# pact-check.sh leg". Nothing in the release pipeline ever runs
# `--services alt-data-hub`, so the moment this leg is narrowed with -run/-skip
# the broker stops receiving alt-data-hub verifications entirely, can-i-deploy
# resolves it to `unknown`, and the all_or_nothing gate blocks every release —
# with a failure message that points at alt-deploy rather than at this file.
#
# This is a source-level assertion because the dry-run prints labels, not
# commands: the bug lives in the go-test selector, which no amount of filter
# exercise can observe.
echo "== cross-repo: alt-backend provider leg must run the whole contract package =="
backend_leg=$(grep -F '"Go: alt-backend provider|go|' "$SCRIPT")
TESTS=$((TESTS + 1))
if [[ -n "$backend_leg" ]]; then
  echo "  PASS: alt-backend provider leg is present"
else
  echo "  FAIL: alt-backend provider leg is present"
  FAILS=$((FAILS + 1))
fi
assert_contains "$backend_leg" "./dataplane/driver/contract/" \
  "alt-backend provider leg targets the shared contract package"
assert_not_contains "$backend_leg" " -run " \
  "alt-backend provider leg must not narrow with -run (drops alt-data-hub verifications)"
assert_not_contains "$backend_leg" " -skip " \
  "alt-backend provider leg must not narrow with -skip (drops alt-data-hub verifications)"

# --- rag-orchestrator consumer/provider role isolation ---
echo "== --services rag-orchestrator --role consumer (dry-run) =="
out=$(run_script --dry-run --publish-only --services rag-orchestrator --role consumer --skip-manual-bridge)
assert_contains "$out" "WOULD RUN: Go: rag-orchestrator consumer" \
  "rag-orchestrator consumer leg runs its own consumer step"
assert_not_contains "$out" "WOULD RUN: Go: rag-orchestrator provider" \
  "rag-orchestrator consumer leg must not run its provider step"
assert_contains "$out" "WOULD PUBLISH: consumer=rag-orchestrator" \
  "rag-orchestrator consumer leg publishes its own pacts"
assert_not_contains "$out" "WOULD PUBLISH: consumer=alt-backend" \
  "rag-orchestrator consumer leg must not publish alt-backend pacts"

echo "== --services rag-orchestrator --role provider (dry-run) =="
out=$(run_script --dry-run --publish-only --services rag-orchestrator --role provider --skip-manual-bridge)
assert_contains "$out" "WOULD RUN: Go: rag-orchestrator provider" \
  "rag-orchestrator provider leg runs its own provider step"
assert_not_contains "$out" "WOULD RUN: Go: rag-orchestrator consumer" \
  "rag-orchestrator provider leg must not run its consumer step"
assert_not_contains "$out" "WOULD PUBLISH:" \
  "rag-orchestrator provider leg must publish 0 pact files"

# --- shared-package Go consumer legs must exclude TestVerify* provider tests ---
#
# Four Go services keep consumer tests and TestVerify* provider verification
# tests in the same contract package. Stage 1 (--role consumer) must pass
# -skip '^TestVerify' so provider verification never executes during the
# consumer publish stage.
echo "== shared-package Go consumer legs skip TestVerify* =="
for svc in pre-processor rag-orchestrator search-indexer mq-hub; do
  consumer_leg=$(grep -F "\"Go: ${svc} consumer|go|" "$SCRIPT" || true)
  TESTS=$((TESTS + 1))
  if [[ -n "$consumer_leg" ]]; then
    echo "  PASS: ${svc} consumer leg is present"
  else
    echo "  FAIL: ${svc} consumer leg is present"
    FAILS=$((FAILS + 1))
  fi
  assert_contains "$consumer_leg" "-skip '^TestVerify'" \
    "${svc} consumer leg skips TestVerify* provider tests in shared package"
done

# Guard against future Go consumer steps adding TestVerify* to a shared package
# without also adding -skip '^TestVerify'.
repo_root="$(cd "$(dirname "$SCRIPT")/.." && pwd)"
while IFS= read -r line; do
  spec="${line#*\"}"
  spec="${spec%\"}"
  IFS='|' read -r label tool wd cmd _ <<<"$spec"
  [[ "$tool" == "go" ]] || continue
  pkg=""
  for tok in $cmd; do
    if [[ "$tok" == ./* ]]; then
      pkg="${tok#./}"
      pkg="${pkg%/}"
      break
    fi
  done
  [[ -n "$pkg" && -d "${repo_root}/${wd}/${pkg}" ]] || continue
  if grep -rq '^func TestVerify' "${repo_root}/${wd}/${pkg}"; then
    assert_contains "$cmd" "-skip '^TestVerify'" \
      "${label} shares package with TestVerify* and passes -skip '^TestVerify'"
  fi
done < <(sed -n '/^STEPS_CONSUMER=(/,/^)/p' "$SCRIPT" | grep -E '^[[:space:]]*"Go: ')

if [[ $FAILS -gt 0 ]]; then
  echo ""
  echo "FAILED: $FAILS of $TESTS assertions failed"
  exit 1
fi

echo ""
echo "ALL PASSED ($TESTS assertions)"
