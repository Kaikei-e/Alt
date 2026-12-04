#!/usr/bin/env python3
"""Verify DB migration role parity across production init and CI fixture.

Parses every role referenced by GRANT ... TO, ALTER ... OWNER TO,
REVOKE ... FROM, and CREATE POLICY ... TO across migrations-atlas/migrations/*.sql
in execution order. Subtracts roles created earlier by migrations
(CREATE ROLE / CREATE USER) and built-in pseudo-roles (PUBLIC, CURRENT_USER,
CURRENT_ROLE, SESSION_USER).

Asserts:
  1. Every remaining pre-migration role is created by BOTH
     db/init/01-create-users.sh (production init) and
     e2e/fixtures/alt-backend/db-init/01-create-roles.sql (CI fixture).
  2. The CI fixture creates no role that no migration references.

Run:
    python3 scripts/tests/test-db-migration-role-parity.py
Exit 0 on green, non-zero on red.
"""

from __future__ import annotations

import importlib.util
import pathlib
import re
import sys
import types

ROOT = pathlib.Path(__file__).resolve().parents[2]
MIGRATIONS_DIR = ROOT / "migrations-atlas" / "migrations"
PROD_INIT_SH = ROOT / "db" / "init" / "01-create-users.sh"
CI_FIXTURE_SQL = ROOT / "e2e" / "fixtures" / "alt-backend" / "db-init" / "01-create-roles.sql"

BUILTIN_ROLES = frozenset({"public", "current_user", "current_role", "session_user"})

_SQL_TOKEN_RE = re.compile(
    r"--[^\n]*"
    r"|/\*[\s\S]*?\*/"
    r"|'(?:''|[^'])*'",
)
_IDENT = r'(?:"([^"]+)"|([A-Za-z_][A-Za-z0-9_$]*))'
_IDENT_START_RE = re.compile(rf"^(?:GROUP\s+)?{_IDENT}", re.IGNORECASE)

_CREATE_ROLE_RE = re.compile(
    rf"\bCREATE\s+(?:ROLE|USER)\s+(?:IF\s+NOT\s+EXISTS\s+)?{_IDENT}",
    re.IGNORECASE,
)
_GRANT_TO_RE = re.compile(
    r"\bGRANT\b[\s\S]*?\bTO\b\s+(?P<roles>[\s\S]+?)(?:\bWITH\b|\bGRANTED\b|$)",
    re.IGNORECASE,
)
_OWNER_TO_RE = re.compile(
    rf"\bALTER\b[\s\S]*?\bOWNER\s+TO\b\s+{_IDENT}",
    re.IGNORECASE,
)
_REVOKE_FROM_RE = re.compile(
    r"\bREVOKE\b[\s\S]*?\bFROM\b\s+(?P<roles>[\s\S]+?)(?:\bCASCADE\b|\bRESTRICT\b|\bGRANTED\b|$)",
    re.IGNORECASE,
)
_POLICY_TO_RE = re.compile(
    r"\bCREATE\s+POLICY\b[\s\S]*?\bTO\b\s+(?P<roles>[\s\S]+?)(?:\bUSING\b|\bWITH\b|$)",
    re.IGNORECASE,
)

_FIXTURE_ARRAY_RE = re.compile(r"\bARRAY\s*\[([\s\S]*?)\]", re.IGNORECASE)
_SQL_STRING_RE = re.compile(r"'((?:''|[^'])*)'")

_SH_VAR_DEFAULT_RE = re.compile(
    r'^([A-Za-z_][A-Za-z0-9_]*)="\$\{[A-Za-z_][A-Za-z0-9_]*:-([^}"$]+)\}"\s*$',
    re.MULTILINE,
)
_SH_VAR_LITERAL_RE = re.compile(
    r'^([A-Za-z_][A-Za-z0-9_]*)=(?:"([A-Za-z_][A-Za-z0-9_$]*)"|\'([A-Za-z_][A-Za-z0-9_$]*)\'|([A-Za-z_][A-Za-z0-9_$]*))\s*$',
    re.MULTILINE,
)
_SH_FOR_ROLE_LOOP_RE = re.compile(
    r"^\s*for\s+([A-Za-z_][A-Za-z0-9_]*)\s+in\s+([^;\n]+);\s*do\b([\s\S]*?)^\s*done\b",
    re.MULTILINE,
)
_SH_CREATE_CALL_RE = re.compile(
    r'^\s*create_or_update_role\s+(?:"?\$(\{)?([A-Za-z_][A-Za-z0-9_]*)(?(1)\})"?|["\']?([A-Za-z_][A-Za-z0-9_$]*)["\']?)',
    re.MULTILINE,
)


def _load_safe_log() -> types.ModuleType:
    path = pathlib.Path(__file__).resolve().parent / "safe_log.py"
    spec = importlib.util.spec_from_file_location("safe_log", path)
    if spec is None or spec.loader is None:
        msg = f"cannot load {path}"
        raise RuntimeError(msg)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


safe_log = _load_safe_log()
check = safe_log.check
safe_log.reset()


def strip_sql_comments_and_strings(sql: str) -> str:
    """Remove SQL comments and replace single-quoted literals with ''."""

    def _repl(match: re.Match[str]) -> str:
        token = match.group(0)
        return "''" if token.startswith("'") else " "

    return _SQL_TOKEN_RE.sub(_repl, sql)


def _normalize_ident(quoted: str | None, unquoted: str | None) -> str:
    if quoted is not None:
        return quoted
    return (unquoted or "").lower()


def _parse_role_list(raw: str) -> list[str]:
    roles: list[str] = []
    for part in raw.split(","):
        item = part.strip()
        if not item:
            continue
        m = _IDENT_START_RE.match(item)
        if not m:
            continue
        role = _normalize_ident(m.group(1), m.group(2))
        if role and role not in BUILTIN_ROLES:
            roles.append(role)
    return roles


def parse_migration_sql_files(
    files: list[tuple[str, str]],
) -> tuple[dict[str, list[str]], dict[str, str], set[str]]:
    """Parse ordered (filename, sql_text) pairs.

    Returns:
      - all_referenced: role -> sorted list of filenames referencing it
      - required_before_migrations: role -> first filename referencing it before any migration creates it
      - created_by_migrations: roles created by CREATE ROLE / CREATE USER in migrations
    """
    created_by_migrations: set[str] = set()
    all_referenced: dict[str, set[str]] = {}
    required_before_migrations: dict[str, str] = {}

    for filename, sql in files:
        cleaned = strip_sql_comments_and_strings(sql)
        for raw_stmt in cleaned.split(";"):
            stmt = raw_stmt.strip()
            if not stmt:
                continue

            referenced_in_stmt: list[str] = []
            for m in _GRANT_TO_RE.finditer(stmt):
                referenced_in_stmt.extend(_parse_role_list(m.group("roles")))
            for m in _OWNER_TO_RE.finditer(stmt):
                role = _normalize_ident(m.group(1), m.group(2))
                if role and role not in BUILTIN_ROLES:
                    referenced_in_stmt.append(role)
            for m in _REVOKE_FROM_RE.finditer(stmt):
                referenced_in_stmt.extend(_parse_role_list(m.group("roles")))
            for m in _POLICY_TO_RE.finditer(stmt):
                referenced_in_stmt.extend(_parse_role_list(m.group("roles")))

            for role in referenced_in_stmt:
                all_referenced.setdefault(role, set()).add(filename)
                if role not in created_by_migrations and role not in required_before_migrations:
                    required_before_migrations[role] = filename

            for m in _CREATE_ROLE_RE.finditer(stmt):
                created = _normalize_ident(m.group(1), m.group(2))
                if created:
                    created_by_migrations.add(created)

    return (
        {role: sorted(fnames) for role, fnames in all_referenced.items()},
        required_before_migrations,
        created_by_migrations,
    )


def extract_fixture_roles(fixture_path: pathlib.Path) -> set[str]:
    """Extract all roles created by the CI fixture SQL."""
    raw = fixture_path.read_text(encoding="utf-8")
    no_comments = re.sub(r"--[^\n]*|/\*[\s\S]*?\*/", " ", raw)
    roles: set[str] = set()
    for arr in _FIXTURE_ARRAY_RE.finditer(no_comments):
        for lit in _SQL_STRING_RE.finditer(arr.group(1)):
            role = lit.group(1).replace("''", "'").strip()
            if role:
                roles.add(role)
    cleaned = strip_sql_comments_and_strings(raw)
    for m in _CREATE_ROLE_RE.finditer(cleaned):
        role = _normalize_ident(m.group(1), m.group(2))
        if role:
            roles.add(role)
    return roles


def parse_prod_init_roles(script_text: str) -> set[str]:
    """Extract roles unconditionally created by db/init/01-create-users.sh."""
    no_comments = "\n".join(
        line for line in script_text.splitlines() if not line.lstrip().startswith("#")
    )

    var_defaults: dict[str, str] = {}
    for m in _SH_VAR_DEFAULT_RE.finditer(no_comments):
        var_defaults[m.group(1)] = m.group(2).strip()
    for m in _SH_VAR_LITERAL_RE.finditer(no_comments):
        val = m.group(2) or m.group(3) or m.group(4) or ""
        var_defaults[m.group(1)] = val.strip()

    roles: set[str] = set()

    # 1. Roles iterated by a `for <var> in ...; do ... create_or_update_role "$<var>" ... done` loop.
    loop_vars: set[str] = set()
    for m in _SH_FOR_ROLE_LOOP_RE.finditer(no_comments):
        loop_var = m.group(1)
        items = m.group(2).split()
        body = m.group(3)
        if re.search(rf'\bcreate_or_update_role\s+"?\$\{{?{re.escape(loop_var)}\}}?"?', body):
            loop_vars.add(loop_var)
            for item in items:
                token = item.strip("\"'")
                if token and not token.startswith("$"):
                    roles.add(token)

    # 2. Direct `create_or_update_role` calls with a literal or defaulted variable.
    for m in _SH_CREATE_CALL_RE.finditer(no_comments):
        var_name = m.group(2)
        literal = m.group(3)
        if var_name:
            if var_name in loop_vars:
                continue
            resolved = var_defaults.get(var_name)
            if resolved:
                roles.add(resolved)
        elif literal:
            roles.add(literal)

    return roles


def _run_parser_self_tests() -> None:
    sys.stdout.write("SQL and shell role parser self-tests\n")
    sample_sql = [
        (
            "001_init.sql",
            """
            -- GRANT SELECT ON t TO comment_only_role;
            CREATE ROLE created_early;
            CREATE USER user_early;
            """,
        ),
        (
            "002_grants.sql",
            """
            GRANT SELECT ON feeds TO created_early, pre_existing_a, PUBLIC WITH GRANT OPTION;
            ALTER TABLE feeds OWNER TO owner_role;
            REVOKE ALL ON DATABASE alt FROM rev_role, CURRENT_USER CASCADE;
            CREATE POLICY p ON feeds FOR SELECT TO pol_role, user_early USING (true);
            DO $$
            DECLARE db_owner text;
            BEGIN
                EXECUTE format('REASSIGN OWNED BY pre_existing_a TO %I', db_owner);
            END;
            $$;
            """,
        ),
    ]
    all_refs, req_init, created = parse_migration_sql_files(sample_sql)
    check(
        "parser extracts roles from GRANT, OWNER TO, REVOKE, CREATE POLICY and ignores comments/strings/builtins",
        set(all_refs)
        == {"created_early", "pre_existing_a", "owner_role", "rev_role", "pol_role", "user_early"},
        f"all_refs={sorted(all_refs)}",
    )
    check(
        "parser subtracts roles created by earlier migrations",
        set(req_init) == {"pre_existing_a", "owner_role", "rev_role", "pol_role"},
        f"req_init={sorted(req_init)}",
    )
    check(
        "parser tracks CREATE ROLE and CREATE USER declarations",
        created == {"created_early", "user_early"},
        f"created={sorted(created)}",
    )
    sample_sh = """#!/bin/bash
OPTIONAL_USER="${DB_USER:-}"
DEFAULT_USER="${SVC_DB_USER:-svc_default_user}"
# for alias_role in commented_role; do
#     create_or_update_role "$alias_role"
# done
for alias_role in alias_one alias_two; do
    create_or_update_role "$alias_role"
done
create_or_update_role "$DEFAULT_USER" "pw"
create_or_update_role "$OPTIONAL_USER" "pw"
"""
    check(
        "prod init parser extracts alias loop and defaulted role variables only",
        parse_prod_init_roles(sample_sh) == {"alias_one", "alias_two", "svc_default_user"},
        f"got={sorted(parse_prod_init_roles(sample_sh))}",
    )


def main() -> int:
    _run_parser_self_tests()

    sys.stdout.write("DB migration role parity (migrations vs prod init vs CI fixture)\n")
    sql_paths = sorted(MIGRATIONS_DIR.glob("*.sql"))
    check("migration SQL files exist", len(sql_paths) > 0, str(MIGRATIONS_DIR))

    migration_inputs = [(p.name, p.read_text(encoding="utf-8")) for p in sql_paths]
    all_referenced, required_init, _created = parse_migration_sql_files(migration_inputs)

    prod_roles = parse_prod_init_roles(PROD_INIT_SH.read_text(encoding="utf-8"))
    check("db/init/01-create-users.sh creates at least one role", len(prod_roles) > 0)

    fixture_roles = extract_fixture_roles(CI_FIXTURE_SQL)
    check("CI fixture defines at least one role", len(fixture_roles) > 0, str(CI_FIXTURE_SQL))

    check(
        "migrations reference at least one pre-init role",
        len(required_init) > 0,
        f"required={sorted(required_init)}",
    )

    missing_prod = sorted(set(required_init) - prod_roles)
    if missing_prod:
        for role in missing_prod:
            sys.stderr.write(
                f"  FAIL detail: role '{role}' required by {required_init[role]} "
                "is missing from db/init/01-create-users.sh\n"
            )
    check(
        "every pre-migration role is created by db/init/01-create-users.sh",
        missing_prod == [],
        f"missing_prod={missing_prod}",
    )

    missing_fixture = sorted(set(required_init) - fixture_roles)
    if missing_fixture:
        for role in missing_fixture:
            sys.stderr.write(
                f"  FAIL detail: role '{role}' required by {required_init[role]} "
                "is missing from e2e/fixtures/alt-backend/db-init/01-create-roles.sql\n"
            )
    check(
        "every pre-migration role is created by CI fixture 01-create-roles.sql",
        missing_fixture == [],
        f"missing_fixture={missing_fixture}",
    )

    unreferenced_fixture = sorted(fixture_roles - set(all_referenced))
    if unreferenced_fixture:
        for role in unreferenced_fixture:
            sys.stderr.write(
                f"  FAIL detail: CI fixture role '{role}' is not referenced by any migration\n"
            )
    check(
        "CI fixture creates no role that no migration references",
        unreferenced_fixture == [],
        f"unreferenced_fixture={unreferenced_fixture}",
    )

    sys.stdout.write(f"\n{safe_log.PASS} passed, {safe_log.FAIL} failed\n")
    return 1 if safe_log.FAIL else 0


if __name__ == "__main__":
    sys.exit(main())
