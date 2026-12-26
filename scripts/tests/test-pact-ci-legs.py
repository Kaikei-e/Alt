#!/usr/bin/env python3
"""Pin ADR-001156: proto-contract.yaml runs every leg that scripts/pact-check.sh registers.

pact-check.sh runs on the deploy host, so a leg that only it runs reports a
broken contract after the merge. Fails if:
  1. A consumer leg of pact-check.sh has no step that runs the same tests
     before the pacts are published, or a provider leg has none after it.
  2. A Go consumer step also collects provider verifications.
  3. A job that verifies against the broker leaves pending pacts on. The
     broker of the workflow starts empty, so every pact is pending there and a
     broken contract does not fail the verification.

Run:
    python3 scripts/tests/test-pact-ci-legs.py
"""

from __future__ import annotations

import pathlib
import re
import shlex
import sys
from typing import TYPE_CHECKING, Any, NamedTuple

import yaml

if TYPE_CHECKING:
    from collections.abc import Iterator

ROOT = pathlib.Path(__file__).resolve().parents[2]
WORKFLOW = ROOT / ".github" / "workflows" / "proto-contract.yaml"
SPEC = re.compile(
    r'^  "(?P<label>[^|"]+)\|\w+\|(?P<wd>[^|]+)\|(?P<cmd>[^|"]+)(\|evidence)?"$', re.M
)


class Run(NamedTuple):
    job: str
    wd: str
    tool: str
    targets: frozenset[str]
    run: str
    skip: str


def parse(job: str, wd: str, command: str) -> Run | None:
    """Reduce one shell command to the tests it selects."""
    words = [w for w in shlex.split(command) if not re.match(r"^[A-Z_]+=", w)]
    if words[:2] == ["go", "test"]:
        args = words[2:]
        run = args[args.index("-run") + 1] if "-run" in args else ""
        skip = args[args.index("-skip") + 1] if "-skip" in args else ""
        packages = frozenset(a.rstrip("/") for a in args if a.startswith("./"))
        return Run(job, wd, "go", packages, run, skip)
    if words[:2] == ["cargo", "test"]:
        return Run(job, wd, "cargo", frozenset({" ".join(words[2:4])}), "", "")
    for i, word in enumerate(words):
        if pathlib.PurePath(word).name == "pytest":
            paths = frozenset(a.rstrip("/") for a in words[i + 1 :] if a.startswith("tests/"))
            return Run(job, wd, "pytest", paths, "", "")
    return None


def workflow_runs(doc: dict[str, Any]) -> Iterator[Run]:
    for job_name, job in doc["jobs"].items():
        legs = job.get("strategy", {}).get("matrix", {}).get("include", [{}])
        for step in job.get("steps", []):
            for leg in legs:
                expand = {f"${{{{ matrix.{k} }}}}": str(v) for k, v in leg.items()}
                wd, body = step.get("working-directory", "."), step.get("run", "")
                for key, value in expand.items():
                    wd, body = wd.replace(key, value), body.replace(key, value)
                body = body.replace("\\\n", " ")
                for line in body.splitlines():
                    inner = re.match(r"^\(cd (\S+) && (.*)\)$", line.strip())
                    where, command = inner.groups() if inner else (wd, line.strip())
                    if "test" in command and (run := parse(job_name, where, command)):
                        yield run


def covers(ci: Run, leg: Run) -> bool:
    if (ci.wd, ci.tool) != (leg.wd, leg.tool) or not leg.targets <= ci.targets | {
        t for t in leg.targets if any(t.startswith(f"{c}/") for c in ci.targets)
    }:
        return False
    if leg.run:
        return re.search(ci.run, leg.run) is not None and not (
            ci.skip and re.search(ci.skip, leg.run)
        )
    return not ci.run


def main() -> int:
    doc = yaml.safe_load(WORKFLOW.read_text(encoding="utf-8"))
    runs = list(workflow_runs(doc))
    # The jobs that wait for the consumer jobs are the ones that see their pacts.
    after = {name for name, job in doc["jobs"].items() if "pact-cdc-go" in job.get("needs", [])}
    registry = (ROOT / "scripts" / "pact-check.sh").read_text(encoding="utf-8")
    failures: list[str] = []
    legs = 0
    for spec in SPEC.finditer(registry):
        leg = parse("", spec["wd"], spec["cmd"])
        if leg is None:
            failures.append(f"cannot read the command of pact-check.sh leg {spec['label']!r}")
            continue
        legs += 1
        provider = " provider" in spec["label"]
        found = [r for r in runs if covers(r, leg) and (r.job in after) == provider]
        if not found:
            failures.append(f"no step runs pact-check.sh leg {spec['label']!r}")
        if any(r.skip != leg.skip for r in found):
            failures.append(f"{spec['label']!r}: the step lacks -skip {leg.skip!r}")
    if legs == 0:
        failures.append("found no legs in scripts/pact-check.sh; its registry moved")

    for name, job in doc["jobs"].items():
        pending_off = str(job.get("env", {}).get("PACT_DISABLE_PENDING")) == "true"
        if "pact-broker" in job.get("services", {}) and not pending_off:
            failures.append(f"job {name}: pending pacts are on, so no contract can fail it")

    if failures:
        sys.stdout.write("FAIL: proto-contract.yaml and scripts/pact-check.sh differ:\n")
        for item in failures:
            sys.stdout.write(f"  - {item}\n")
        return 1
    sys.stdout.write(f"OK: proto-contract.yaml runs all {legs} legs of scripts/pact-check.sh.\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
