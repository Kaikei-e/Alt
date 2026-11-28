#!/usr/bin/env python3
"""Emit the GitHub Actions job matrices for an E2E Playwright workflow.

    python3 e2e/playwright/_lib/ci-matrix.py                                     # human-readable (default: e2e-playwright.yml)
    python3 e2e/playwright/_lib/ci-matrix.py --workflow alt-frontend-sv.yml      # matrices for a dedicated workflow
    python3 e2e/playwright/_lib/ci-matrix.py --github                            # writes $GITHUB_OUTPUT

Three matrices come out of `e2e/playwright/suites.yaml`:

    single        suites that run as one job     -> ["mq-hub", "auth-hub", ...]
    shardedBuild  suites that fan out            -> ["alt-backend"]
    shardedRun    one entry per (suite, shard)   -> [{"suite": …, "shard": "1/4"}, …]

Each suite in `suites.yaml` may declare an optional `workflow:` field naming the
bare filename of the workflow under `.github/workflows/` that owns it in PR CI
(default: `e2e-playwright.yml`). Passing `--workflow <file>` emits the matrices
for the suites owned by `<file>` and logs skipped suites (with their owning
workflow) to stderr; any `workflow` value that is not a bare filename of an
existing file under `.github/workflows/` fails with exit code 1.

Why generate rather than hand-write
-----------------------------------
The shard count is a property of a suite — how long it takes — and it lives in
suites.yaml next to that suite's other facts. Hand-written matrices drift from
it silently and in the direction that hurts: someone raises `shards: 4` to
`6` because the suite got slower, CI keeps running four, and the change reads
as having been made. Generating the matrix means suites.yaml is the only place
the number exists.

A sharded suite gets its images built once and handed to its shards as an
artifact; an unsharded one builds in the same job that runs it. Splitting the
matrices this way is what keeps a four-shard suite from repeating the same
three image builds four times — the dominant cost of the job, and one that
does not parallelise away.
"""

from __future__ import annotations

import argparse
import importlib.util
import json
import os
import sys
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[3]
SUITES_YAML = ROOT / "e2e" / "playwright" / "suites.yaml"
SERVICES_YAML = ROOT / "services.yaml"
WORKFLOWS_DIR = ROOT / ".github" / "workflows"
DEFAULT_WORKFLOW = "e2e-playwright.yml"


def _load_build_images_module():
    script_path = Path(__file__).with_name("build-images.py")
    spec = importlib.util.spec_from_file_location("e2e_build_images", script_path)
    if spec is None or spec.loader is None:
        raise RuntimeError(f"cannot load {script_path}")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def _service_build_dir(image: str, services: dict[str, dict]) -> str | None:
    entry = services.get(image)
    if entry is None:
        return None
    spec = entry.get("build") or {}
    return str(spec.get("dir", image)).strip("/")


def _plan_shared_builds(
    suites_doc: dict,
    services: dict[str, dict],
    workflow_suites: dict[str, list[str]],
    sharded_suites: set[str],
    changed_files: list[str] | None,
) -> dict[str, object]:
    build_images = _load_build_images_module()
    workflow_images = {img for imgs in workflow_suites.values() for img in imgs}
    changed_images, build_all = build_images.resolve_changed_images(
        changed_files, suites_doc, services, workflow_images
    )

    # An image benefits from a shared pre-build when >=2 suites use it or when
    # a sharded suite uses it. Also pull in sibling images from the same
    # services.yaml build.dir (e.g. alt-harvester alongside alt-backend and
    # alt-data-hub) so all binaries from one module build once with warm cache.
    usage: dict[str, list[str]] = {}
    for suite_name, imgs in workflow_suites.items():
        for img in imgs:
            usage.setdefault(img, []).append(suite_name)

    shared_candidates = {
        img
        for img, consumers in usage.items()
        if len(consumers) >= 2 or any(s in sharded_suites for s in consumers)
    }
    shared_dirs = {
        d for img in shared_candidates if (d := _service_build_dir(img, services)) is not None
    }
    for img in workflow_images:
        d = _service_build_dir(img, services)
        if d is not None and d in shared_dirs:
            shared_candidates.add(img)

    shared_to_build = sorted(shared_candidates & changed_images)

    # Group shared_to_build into connected components over shared suites and
    # shared build.dir so every suite consumes at most one shared artifact.
    parent = {img: img for img in shared_to_build}

    def find(x: str) -> str:
        while parent[x] != x:
            parent[x] = parent[parent[x]]
            x = parent[x]
        return x

    def union(a: str, b: str) -> None:
        ra, rb = find(a), find(b)
        if ra != rb:
            if ra < rb:
                parent[rb] = ra
            else:
                parent[ra] = rb

    shared_set = set(shared_to_build)
    for imgs in workflow_suites.values():
        present = [img for img in imgs if img in shared_set]
        for other in present[1:]:
            union(present[0], other)

    by_dir: dict[str, list[str]] = {}
    for img in shared_to_build:
        d = _service_build_dir(img, services)
        if d is not None:
            by_dir.setdefault(d, []).append(img)
    for imgs in by_dir.values():
        for other in imgs[1:]:
            union(imgs[0], other)

    components: dict[str, list[str]] = {}
    for img in shared_to_build:
        components.setdefault(find(img), []).append(img)

    shared_builds: list[dict[str, str]] = []
    suite_artifact: dict[str, str] = {name: "" for name in workflow_suites}
    for comp_images in sorted(components.values(), key=lambda items: items[0]):
        comp_suites = sorted(
            {suite for img in comp_images for suite in usage.get(img, ())}
        )
        artifact_name = f"shared-images-{comp_suites[0]}"
        shared_builds.append(
            {
                "name": artifact_name,
                "images": ",".join(sorted(comp_images)),
            }
        )
        for suite in comp_suites:
            suite_artifact[suite] = artifact_name

    shared_builds.sort(key=lambda item: item["name"])
    return {
        "buildAll": build_all,
        "changedImages": sorted(workflow_images) if build_all else sorted(changed_images),
        "sharedBuilds": shared_builds,
        "sharedImages": shared_to_build,
        "hasSharedBuilds": bool(shared_builds),
        "suiteArtifact": suite_artifact,
    }


def _validate_workflow_name(value: object, *, label: str) -> str | None:
    if (
        not isinstance(value, str)
        or not value
        or Path(value).name != value
        or "/" in value
        or "\\" in value
        or value in {".", ".."}
    ):
        print(
            f"{label}: workflow {value!r} must be a bare filename under {WORKFLOWS_DIR}",
            file=sys.stderr,
        )
        return None
    if not (WORKFLOWS_DIR / value).is_file():
        print(
            f"{label}: workflow {value!r} does not exist under {WORKFLOWS_DIR}",
            file=sys.stderr,
        )
        return None
    return value


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--github",
        action="store_true",
        help="append the matrices to $GITHUB_OUTPUT as JSON",
    )
    parser.add_argument(
        "--workflow",
        default=DEFAULT_WORKFLOW,
        help=f"emit matrices for suites owned by this workflow under .github/workflows/ (default: {DEFAULT_WORKFLOW})",
    )
    parser.add_argument(
        "--plan-builds",
        action="store_true",
        help="also emit selective image-build and shared-artifact plan outputs",
    )
    parser.add_argument(
        "--changed-files",
        help="file containing newline-separated changed repo paths for --plan-builds",
    )
    parser.add_argument(
        "--build-all",
        action="store_true",
        help="force full image rebuilds when --plan-builds is set",
    )
    args = parser.parse_args()

    target_workflow = _validate_workflow_name(args.workflow, label="--workflow")
    if target_workflow is None:
        return 1

    with SUITES_YAML.open() as handle:
        suites_doc = yaml.safe_load(handle) or {}
    suites = suites_doc.get("suites", {})

    if not suites:
        print(f"{SUITES_YAML} declares no suites", file=sys.stderr)
        return 1

    single: list[str] = []
    sharded_build: list[str] = []
    sharded_run: list[dict[str, str]] = []
    workflow_suites: dict[str, list[str]] = {}
    sharded_set: set[str] = set()

    for name in sorted(suites):
        entry = suites[name] or {}
        raw_workflow = entry.get("workflow", DEFAULT_WORKFLOW)
        suite_workflow = _validate_workflow_name(
            raw_workflow, label=f"suite {name!r}"
        )
        if suite_workflow is None:
            return 1
        if suite_workflow != target_workflow:
            print(
                f"skipping suite {name} (owned by {suite_workflow})",
                file=sys.stderr,
            )
            continue
        workflow_suites[name] = list(entry.get("images") or [])
        shards = entry.get("shards")
        if shards is None or int(shards) <= 1:
            single.append(name)
            continue
        sharded_set.add(name)
        total = int(shards)
        sharded_build.append(name)
        sharded_run.extend(
            {"suite": name, "shard": f"{index}/{total}", "index": str(index)}
            for index in range(1, total + 1)
        )

    outputs = {
        "single": json.dumps(single),
        "shardedBuild": json.dumps(sharded_build),
        "shardedRun": json.dumps(sharded_run),
        # GitHub skips a matrix job whose list is empty, but `strategy.matrix`
        # rejects an empty array outright, so each consumer needs an `if:` as
        # well. These booleans are what those `if:`s read.
        "hasSingle": json.dumps(bool(single)),
        "hasSharded": json.dumps(bool(sharded_build)),
    }

    if args.plan_builds:
        build_images = _load_build_images_module()
        services = build_images.service_index(build_images.load(SERVICES_YAML))
        changed_files: list[str] | None = None
        if not args.build_all and args.changed_files:
            try:
                changed_files = (
                    Path(args.changed_files).read_text(encoding="utf-8").splitlines()
                )
            except OSError as exc:
                print(
                    f"warning: cannot read {args.changed_files} ({exc}); failing safe to build-all",
                    file=sys.stderr,
                )
                changed_files = None
        plan = _plan_shared_builds(
            suites_doc, services, workflow_suites, sharded_set, changed_files
        )
        suite_artifact = plan["suiteArtifact"]
        assert isinstance(suite_artifact, dict)
        sharded_run_planned = [
            {**entry, "sharedArtifact": suite_artifact[entry["suite"]]}
            for entry in sharded_run
        ]
        single_plan = [
            {"suite": name, "sharedArtifact": suite_artifact[name]}
            for name in single
        ]
        outputs["shardedRun"] = json.dumps(sharded_run_planned)
        outputs["singlePlan"] = json.dumps(single_plan)
        outputs["buildAll"] = json.dumps(plan["buildAll"])
        outputs["changedImages"] = json.dumps(plan["changedImages"])
        outputs["sharedBuilds"] = json.dumps(plan["sharedBuilds"])
        outputs["sharedImages"] = json.dumps(plan["sharedImages"])
        outputs["hasSharedBuilds"] = json.dumps(plan["hasSharedBuilds"])

    if args.github:
        target = os.environ.get("GITHUB_OUTPUT")
        if not target:
            print("--github given but GITHUB_OUTPUT is not set", file=sys.stderr)
            return 1
        with open(target, "a", encoding="utf-8") as handle:
            for key, value in outputs.items():
                handle.write(f"{key}={value}\n")

    for key, value in outputs.items():
        print(f"{key}={value}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
