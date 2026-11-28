#!/usr/bin/env python3
"""Build the container images one Playwright E2E suite's staging slice needs.

    python3 e2e/playwright/_lib/build-images.py <suite> [--dry-run]

Reads `e2e/playwright/suites.yaml` for *which* images a suite needs and
`services.yaml` — the repository's existing registry — for *how* to build each
one. Nothing about a build lives in two places: the alt-backend trio's
`--build-arg BINARY=` is declared once, in services.yaml, and both CI and a
developer's laptop reach it through here.

Environment
-----------
    IMAGE_TAG   tag to apply (default: ci). `run.sh` defaults to the same, so
                `build-images.py mq-hub && bash e2e/playwright/mq-hub/run.sh`
                tests what you just built.
    GHCR_OWNER  registry namespace (default: kaikei-e)
    NO_CACHE=1  skip the registry layer-cache import

Layer cache
-----------
Each build imports `ghcr.io/<owner>/alt-<cache-key>:buildcache`, the cache
docker-build.yaml publishes on pushes to main. The cache key is the *source
directory*, not the image name: alt-backend, alt-harvester and alt-data-hub
are three images out of one Go module whose dependency layers sit above
`ARG BINARY`, so builds 2 and 3 are nearly free once build 1 is warm. Keying on
the image name instead would give each of them a cold cache.
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
import time
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[3]
SUITES_YAML = ROOT / "e2e" / "playwright" / "suites.yaml"
SERVICES_YAML = ROOT / "services.yaml"

# Any change to these shared build-wiring files invalidates selective image
# reuse and forces a full rebuild of every image in the workflow.
GLOBAL_REBUILD_FILES = frozenset(
    {
        "services.yaml",
        "e2e/playwright/suites.yaml",
        "e2e/playwright/_lib/build-images.py",
        ".github/workflows/e2e-playwright.yml",
    }
)

PULL_MAX_ATTEMPTS = 3
PULL_BACKOFF_SECS = 5


class BuildError(RuntimeError):
    """A build could not be described or did not succeed."""


def load(path: Path) -> dict:
    try:
        with path.open() as handle:
            return yaml.safe_load(handle) or {}
    except OSError as exc:
        raise BuildError(f"cannot read {path}: {exc}") from exc


def service_index(registry: dict) -> dict[str, dict]:
    return {entry["name"]: entry for entry in registry.get("services", [])}


def image_watch_paths(
    image: str,
    suites: dict,
    services: dict[str, dict],
) -> tuple[list[str], bool]:
    """Return (repo-relative prefixes/files, is_stub) for an image.

    Stubs are never published to GHCR `:main`, so callers must always build them
    from the working tree (unless already preloaded via `--skip-images`).
    """
    stub = (suites.get("stubs") or {}).get(image)
    if stub is not None:
        return [str(stub["context"]).strip("/")], True
    entry = services.get(image)
    if entry is not None:
        spec = entry.get("build") or {}
        paths = [str(spec.get("dir", image)).strip("/")]
        declared = spec.get("dockerfile")
        if declared:
            declared_clean = str(declared).strip("/")
            if declared_clean not in paths:
                paths.append(declared_clean)
        return paths, False
    raise BuildError(
        f"image '{image}' is neither a service in services.yaml nor a stub in "
        f"{SUITES_YAML.relative_to(ROOT)}. Add it to one of them."
    )


def resolve_changed_images(
    changed_files: list[str] | None,
    suites: dict,
    services: dict[str, dict],
    candidate_images: set[str] | None = None,
) -> tuple[set[str], bool]:
    """Resolve which candidate images must be built from the working tree.

    Returns `(images_to_build, build_all)`. When `changed_files` is `None` (diff
    unavailable, force-push, or `workflow_dispatch`) or touches a global
    build-wiring file, fails safe with `build_all = True`.
    """
    if candidate_images is None:
        candidate_images = {
            img
            for entry in (suites.get("suites") or {}).values()
            for img in ((entry or {}).get("images") or [])
        }
    if changed_files is None:
        return set(candidate_images), True

    normalized = [f.strip().lstrip("./") for f in changed_files if f.strip()]
    if any(f in GLOBAL_REBUILD_FILES for f in normalized):
        return set(candidate_images), True

    changed: set[str] = set()
    for image in candidate_images:
        watch_paths, is_stub = image_watch_paths(image, suites, services)
        if is_stub:
            changed.add(image)
            continue
        if any(
            path == watch or path.startswith(f"{watch}/")
            for path in normalized
            for watch in watch_paths
        ):
            changed.add(image)
    return changed, False


def parse_image_list(raw: str | None) -> tuple[set[str], bool]:
    """Parse a JSON array, comma-separated list, or '*' wildcard (raw or JSON-quoted)."""
    if raw is None or not raw.strip():
        return set(), False
    text = raw.strip()
    if text == "*":
        return set(), True
    if text.startswith('"'):
        try:
            parsed_str = json.loads(text)
        except json.JSONDecodeError as exc:
            raise BuildError(f"invalid JSON image list {raw!r}: {exc}") from exc
        if parsed_str == "*":
            return set(), True
        if isinstance(parsed_str, str):
            return {item.strip() for item in parsed_str.split(",") if item.strip()}, False
        raise BuildError(f"expected JSON string or array for image list, got {type(parsed_str).__name__}")
    if text.startswith("["):
        try:
            parsed = json.loads(text)
        except json.JSONDecodeError as exc:
            raise BuildError(f"invalid JSON image list {raw!r}: {exc}") from exc
        if not isinstance(parsed, list):
            raise BuildError(f"expected JSON array for image list, got {type(parsed).__name__}")
        return {str(item).strip() for item in parsed if str(item).strip()}, False
    return {item.strip() for item in text.split(",") if item.strip()}, False


def pull_and_tag(image: str, tag: str, owner: str, dry_run: bool = False) -> bool:
    """Pull an unchanged service image from GHCR `:main` and tag it as `:{tag}`.

    Returns False on pull/tag failure so the caller can transparently fall back
    to building from source.
    """
    source_ref = f"ghcr.io/{owner}/alt-{image}:main"
    target_ref = f"ghcr.io/{owner}/alt-{image}:{tag}"
    pull_cmd = ["docker", "pull", source_ref]
    tag_cmd = ["docker", "tag", source_ref, target_ref]

    if dry_run:
        print(f"==> {' '.join(pull_cmd)}", file=sys.stderr)
        print(f"==> {' '.join(tag_cmd)}", file=sys.stderr)
        return True

    pulled = False
    for attempt in range(1, PULL_MAX_ATTEMPTS + 1):
        print(f"==> {' '.join(pull_cmd)}", file=sys.stderr)
        result = subprocess.run(pull_cmd, cwd=ROOT, check=False)
        if result.returncode == 0:
            pulled = True
            break
        if attempt < PULL_MAX_ATTEMPTS:
            delay = attempt * PULL_BACKOFF_SECS
            print(
                f"docker pull {source_ref} attempt {attempt}/{PULL_MAX_ATTEMPTS} failed; "
                f"retrying in {delay}s",
                file=sys.stderr,
            )
            time.sleep(delay)

    if not pulled:
        print(
            f"warning: could not pull {source_ref}; falling back to building '{image}' from source",
            file=sys.stderr,
        )
        return False

    print(f"==> {' '.join(tag_cmd)}", file=sys.stderr)
    tag_result = subprocess.run(tag_cmd, cwd=ROOT, check=False)
    if tag_result.returncode != 0:
        print(
            f"warning: could not tag {source_ref} -> {target_ref}; "
            f"falling back to building '{image}' from source",
            file=sys.stderr,
        )
        return False
    return True


def discover_dockerfile(directory: Path, name: str) -> Path:
    """Find the Dockerfile for a service that declares no explicit path.

    services.yaml's fallback rule is "Dockerfile discovered under that
    directory". In practice that means `Dockerfile` or `Dockerfile.<name>`;
    anything else is ambiguous and must be declared, so this raises rather than
    guessing — a guessed Dockerfile builds the wrong image and the suite then
    fails somewhere far from the cause.
    """
    for candidate in (directory / "Dockerfile", directory / f"Dockerfile.{name}"):
        if candidate.is_file():
            return candidate
    found = sorted(p for p in directory.glob("Dockerfile*") if p.is_file())
    if len(found) == 1:
        return found[0]
    raise BuildError(
        f"cannot determine the Dockerfile for '{name}' under {directory} "
        f"(candidates: {[p.name for p in found] or 'none'}). Declare "
        f"build.dockerfile for it in services.yaml."
    )


def build_command(
    image: str,
    suites: dict,
    services: dict[str, dict],
    tag: str,
    owner: str,
    use_cache: bool,
) -> list[str]:
    stub = suites.get("stubs", {}).get(image)
    entry = services.get(image)

    if stub is not None:
        context = ROOT / stub["context"]
        dockerfile = context / "Dockerfile"
        # No cache refs: docker-build.yaml builds registered services only, so
        # no `:buildcache` is ever published for a stub. Importing one that does
        # not exist costs a registry round-trip and a warning on every build for
        # nothing — and these contexts are a few hundred lines each.
        cache_keys: list[str] = []
        build_args: dict[str, str] = {}
    elif entry is not None:
        spec = entry.get("build") or {}
        # The historical fallback: the service name is its directory.
        source_dir = ROOT / spec.get("dir", image)
        context = source_dir
        declared = spec.get("dockerfile")
        dockerfile = ROOT / declared if declared else discover_dockerfile(source_dir, image)
        # Mirrors docker-build.yaml: the image's own buildcache, plus the
        # source directory's when they differ. alt-backend, alt-harvester and
        # alt-data-hub are three images out of one Go module whose dependency
        # layers sit above `ARG BINARY`, so the shared `alt-alt-backend` cache
        # is what makes builds 2 and 3 nearly free. Keying only on the image
        # name would give each of them a cold cache.
        cache_keys = [image] if source_dir.name == image else [image, source_dir.name]
        build_args = {str(k): str(v) for k, v in (spec.get("args") or {}).items()}
    else:
        raise BuildError(
            f"image '{image}' is neither a service in services.yaml nor a stub in "
            f"{SUITES_YAML.relative_to(ROOT)}. Add it to one of them."
        )

    if not dockerfile.is_file():
        raise BuildError(f"{dockerfile} does not exist (image '{image}')")

    command = ["docker", "buildx", "build"]
    if use_cache:
        for key in cache_keys:
            command += [
                "--cache-from",
                f"type=registry,ref=ghcr.io/{owner}/alt-{key}:buildcache",
            ]
    for key, value in build_args.items():
        command += ["--build-arg", f"{key}={value}"]
    command += [
        "-t",
        f"ghcr.io/{owner}/alt-{image}:{tag}",
        "-f",
        str(dockerfile),
        str(context),
    ]
    return command


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "suite",
        nargs="?",
        help="a key under `suites:` in e2e/playwright/suites.yaml",
    )
    parser.add_argument(
        "--images",
        help="explicit comma-separated or JSON list of image names to build/print (instead of a suite)",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="print the docker commands instead of running them",
    )
    parser.add_argument(
        "--print-images",
        action="store_true",
        help=(
            "print the fully-qualified image references, space-separated, and "
            "build nothing. CI feeds this to `docker save` so the list of "
            "images handed to a suite's shards comes from the same manifest "
            "that built them"
        ),
    )
    parser.add_argument(
        "--changed-files",
        help="newline-separated file of changed repo paths ('-' for stdin); unchanged services pull :main",
    )
    parser.add_argument(
        "--changed-images",
        help="JSON array, comma-separated list, or '*' of images to build from source; others pull :main",
    )
    parser.add_argument(
        "--skip-images",
        help="JSON array or comma-separated list of images already loaded into the daemon to skip",
    )
    args = parser.parse_args()

    if bool(args.suite) == bool(args.images):
        print("specify either <suite> or --images, not both/neither", file=sys.stderr)
        return 2

    tag = os.environ.get("IMAGE_TAG", "ci")
    owner = os.environ.get("GHCR_OWNER", "kaikei-e")
    use_cache = os.environ.get("NO_CACHE", "") != "1"

    suites = load(SUITES_YAML)
    services = service_index(load(SERVICES_YAML))

    if args.images:
        raw_images = args.images.strip()
        if raw_images.startswith("["):
            parsed = json.loads(raw_images)
            images = [str(item).strip() for item in parsed if str(item).strip()]
        else:
            images = [item.strip() for item in raw_images.split(",") if item.strip()]
    else:
        entry = suites.get("suites", {}).get(args.suite)
        if entry is None:
            known = ", ".join(sorted(suites.get("suites", {})))
            print(f"unknown suite '{args.suite}'. Known suites: {known}", file=sys.stderr)
            return 2
        images = list(entry.get("images") or [])

    if not images:
        label = f"suite '{args.suite}'" if args.suite else "--images"
        print(f"{label} declares no images to build", file=sys.stderr)
        return 0

    if args.print_images:
        print(" ".join(f"ghcr.io/{owner}/alt-{image}:{tag}" for image in images))
        return 0

    skip_set, _ = parse_image_list(args.skip_images)

    selective = args.changed_images is not None or args.changed_files is not None
    build_all = not selective
    changed_set: set[str] = set()
    if args.changed_images is not None:
        changed_set, build_all = parse_image_list(args.changed_images)
    elif args.changed_files is not None:
        if args.changed_files == "-":
            changed_lines: list[str] | None = sys.stdin.read().splitlines()
        else:
            try:
                changed_lines = Path(args.changed_files).read_text(encoding="utf-8").splitlines()
            except OSError as exc:
                print(
                    f"warning: cannot read {args.changed_files} ({exc}); building all images",
                    file=sys.stderr,
                )
                changed_lines = None
        changed_set, build_all = resolve_changed_images(
            changed_lines, suites, services, set(images)
        )

    for image in images:
        if image in skip_set:
            print(f"==> skipping '{image}' (already loaded from shared artifact)", file=sys.stderr)
            continue

        _, is_stub = image_watch_paths(image, suites, services)
        need_build = build_all or is_stub or (image in changed_set)
        if not need_build and pull_and_tag(image, tag, owner, dry_run=args.dry_run):
            continue

        command = build_command(image, suites, services, tag, owner, use_cache)
        print(f"==> {' '.join(command)}", file=sys.stderr)
        if args.dry_run:
            continue
        result = subprocess.run(command, cwd=ROOT, check=False)
        if result.returncode != 0:
            print(f"build failed for image '{image}'", file=sys.stderr)
            return result.returncode

    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except BuildError as error:
        print(f"error: {error}", file=sys.stderr)
        sys.exit(1)
