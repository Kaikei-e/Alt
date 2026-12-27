#!/usr/bin/env python3
"""Refuse `env_file` entries that hand one dotenv to more than one service.

The host `.env` holds every database password and signing key of the stack.
`env_file: ../.env` copies all of it into the container, whether or not the
service reads any of it, and next to the `*_FILE` secrets it makes pointless.
A service names what it reads under `environment:` instead.

Two rules, over every compose file in the repository (fragments under `x-*`
included, because an anchor is one alias away from a service):

- no `env_file` entry may point at a shared dotenv (`.env`, `.env.*`);
- no other env file may be used by two services.

A file that belongs to a single service (a model preset, the backup settings)
is fine. `include: [{env_file: ...}]` only feeds `${VAR}` interpolation, so it
is not a finding.

Run:
    python3 scripts/compose-env-file-audit.py
"""

from __future__ import annotations

import argparse
import posixpath
import sys
from collections.abc import Iterator
from pathlib import Path

from compose_include import REPO_ROOT, load_yaml


def compose_files(repo_root: Path = REPO_ROOT) -> list[Path]:
    return sorted([*repo_root.glob("compose/*.yaml"), *repo_root.glob("compose.*.yaml")])


def env_file_paths(value: object) -> list[str]:
    """Paths of an `env_file` value in its string, list and `{path: ...}` forms."""
    items = value if isinstance(value, list) else [value]
    return [str(i["path"] if isinstance(i, dict) else i) for i in items if i]


def _env_files(node: object, where: tuple[str, ...]) -> Iterator[tuple[tuple[str, ...], str]]:
    if isinstance(node, dict):
        for key, value in node.items():
            if key == "env_file":
                yield from ((where, path) for path in env_file_paths(value))
            else:
                yield from _env_files(value, (*where, str(key)))
    elif isinstance(node, list):
        for item in node:
            yield from _env_files(item, where)


def violations(files: list[Path], repo_root: Path = REPO_ROOT) -> list[str]:
    found: list[str] = []
    users: dict[str, set[str]] = {}
    for file in files:
        rel = file.relative_to(repo_root).as_posix()
        document = {k: v for k, v in load_yaml(file).items() if k != "include"}
        for where, path in _env_files(document, ()):
            if posixpath.basename(path).startswith(".env"):
                found.append(
                    f"{rel}: {'.'.join(where)} loads the shared {path} through env_file; "
                    f"name the variables it reads under environment instead"
                )
            elif where[0] == "services":
                resolved = posixpath.normpath(posixpath.join(posixpath.dirname(rel), path))
                users.setdefault(resolved, set()).add(where[1])
    found.extend(
        f"{path} is an env_file of {', '.join(sorted(names))}; an env file belongs to one service"
        for path, names in sorted(users.items())
        if len(names) > 1
    )
    return found


def main() -> int:
    argparse.ArgumentParser(description=__doc__).parse_args()
    files = compose_files()
    found = violations(files)
    if found:
        sys.stdout.write("env_file hands a shared dotenv to a container:\n")
        for item in found:
            sys.stdout.write(f"  - {item}\n")
        return 1
    sys.stdout.write(f"OK: no shared env_file in {len(files)} compose files\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
