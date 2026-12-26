#!/usr/bin/env python3
"""Check that seed SQL files only reference tables and columns created by migrations."""

from __future__ import annotations

import re
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[2]
MIGRATIONS_DIR = REPO_ROOT / "migrations-atlas" / "migrations"
SEED_DIRS = [REPO_ROOT / "db" / "seeds", REPO_ROOT / "db" / "init"]

NON_COLUMN_KEYWORDS = {
    "constraint",
    "primary",
    "unique",
    "foreign",
    "check",
    "exclude",
    "like",
}


def strip_sql_comments(sql: str) -> str:
    """Remove -- line comments and /* ... */ block comments while preserving quoted strings."""
    out: list[str] = []
    i = 0
    n = len(sql)
    while i < n:
        ch = sql[i]
        if ch == "'":
            out.append(ch)
            i += 1
            while i < n:
                out.append(sql[i])
                if sql[i] == "'":
                    if i + 1 < n and sql[i + 1] == "'":
                        out.append(sql[i + 1])
                        i += 2
                        continue
                    i += 1
                    break
                i += 1
        elif ch == "-" and i + 1 < n and sql[i + 1] == "-":
            while i < n and sql[i] != "\n":
                i += 1
        elif ch == "/" and i + 1 < n and sql[i + 1] == "*":
            i += 2
            while i + 1 < n and not (sql[i] == "*" and sql[i + 1] == "/"):
                i += 1
            i += 2
        else:
            out.append(ch)
            i += 1
    return "".join(out)


def split_top_level(text: str, sep: str = ",") -> list[str]:
    """Split text by sep outside parentheses and single-quoted strings."""
    parts: list[str] = []
    depth = 0
    in_quote = False
    start = 0
    i = 0
    while i < len(text):
        ch = text[i]
        if ch == "'":
            if in_quote and i + 1 < len(text) and text[i + 1] == "'":
                i += 2
                continue
            in_quote = not in_quote
        elif not in_quote:
            if ch == "(":
                depth += 1
            elif ch == ")":
                depth = max(0, depth - 1)
            elif ch == sep and depth == 0:
                part = text[start:i].strip()
                if part:
                    parts.append(part)
                start = i + 1
        i += 1
    tail = text[start:].strip()
    if tail:
        parts.append(tail)
    return parts


def find_matching_paren(text: str, open_idx: int) -> int:
    depth = 0
    in_quote = False
    i = open_idx
    while i < len(text):
        ch = text[i]
        if ch == "'":
            if in_quote and i + 1 < len(text) and text[i + 1] == "'":
                i += 2
                continue
            in_quote = not in_quote
        elif not in_quote:
            if ch == "(":
                depth += 1
            elif ch == ")":
                depth -= 1
                if depth == 0:
                    return i
        i += 1
    return -1


def norm_ident(name: str) -> str:
    name = name.strip().strip('"')
    if "." in name:
        name = name.split(".")[-1].strip('"')
    return name.lower()


def parse_column_flags(definition: str) -> tuple[bool, bool]:
    upper = definition.upper()
    not_null = bool(re.search(r"\bNOT\s+NULL\b", upper) or re.search(r"\bPRIMARY\s+KEY\b", upper))
    has_default = bool(
        re.search(r"\bDEFAULT\b", upper)
        or re.search(r"\bSERIAL\b", upper)
        or re.search(r"\bBIGSERIAL\b", upper)
        or re.search(r"\bIDENTITY\b", upper)
    )
    return not_null, has_default


def _apply_create_tables(sql: str, tables: dict[str, dict[str, tuple[bool, bool]]]) -> None:
    for match in re.finditer(
        r"\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([\w.\"]+)\s*\(",
        sql,
        re.IGNORECASE,
    ):
        table = norm_ident(match.group(1))
        open_idx = match.end() - 1
        close_idx = find_matching_paren(sql, open_idx)
        if close_idx == -1 or table in tables:
            continue
        cols: dict[str, tuple[bool, bool]] = {}
        for item in split_top_level(sql[open_idx + 1 : close_idx]):
            tokens = item.split()
            if not tokens:
                continue
            first = norm_ident(tokens[0])
            if first not in NON_COLUMN_KEYWORDS:
                cols[first] = parse_column_flags(item)
        tables[table] = cols


def _apply_alter_column(cols: dict[str, tuple[bool, bool]], col: str, op: str) -> None:
    if col not in cols:
        return
    not_null, has_default = cols[col]
    flags = {
        "SET NOT NULL": (True, has_default),
        "DROP NOT NULL": (False, has_default),
        "SET DEFAULT": (not_null, True),
        "DROP DEFAULT": (not_null, False),
    }
    if op in flags:
        cols[col] = flags[op]


def _apply_alter_action(cols: dict[str, tuple[bool, bool]], action: str) -> None:
    add_m = re.match(
        r"^ADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?([\w\"]+)\s+(.*)$",
        action,
        re.IGNORECASE | re.DOTALL,
    )
    if add_m:
        col = norm_ident(add_m.group(1))
        if col not in NON_COLUMN_KEYWORDS:
            cols.setdefault(col, parse_column_flags(add_m.group(2)))
        return

    drop_m = re.match(
        r"^DROP\s+(?:COLUMN\s+)?(?:IF\s+EXISTS\s+)?([\w\"]+)",
        action,
        re.IGNORECASE,
    )
    if drop_m:
        col = norm_ident(drop_m.group(1))
        if col != "constraint":
            cols.pop(col, None)
        return

    ren_m = re.match(
        r"^RENAME\s+(?:COLUMN\s+)?([\w\"]+)\s+TO\s+([\w\"]+)",
        action,
        re.IGNORECASE,
    )
    if ren_m:
        old_col = norm_ident(ren_m.group(1))
        new_col = norm_ident(ren_m.group(2))
        if old_col in cols:
            cols[new_col] = cols.pop(old_col)
        return

    alt_m = re.match(
        r"^ALTER\s+(?:COLUMN\s+)?([\w\"]+)\s+(SET\s+NOT\s+NULL|DROP\s+NOT\s+NULL|SET\s+DEFAULT|DROP\s+DEFAULT)",
        action,
        re.IGNORECASE,
    )
    if alt_m:
        op = " ".join(alt_m.group(2).upper().split())
        _apply_alter_column(cols, norm_ident(alt_m.group(1)), op)


def build_schema(migrations_dir: Path) -> dict[str, dict[str, tuple[bool, bool]]]:
    """Return {table: {column: (not_null, has_default)}} after replaying migrations in order."""
    tables: dict[str, dict[str, tuple[bool, bool]]] = {}

    for path in sorted(migrations_dir.glob("*.sql")):
        sql = strip_sql_comments(path.read_text(encoding="utf-8"))
        _apply_create_tables(sql, tables)

        for match in re.finditer(
            r"\bDROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?([\w.\"]+)",
            sql,
            re.IGNORECASE,
        ):
            tables.pop(norm_ident(match.group(1)), None)

        for match in re.finditer(
            r"\bALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?([\w.\"]+)\s+(.*?);",
            sql,
            re.IGNORECASE | re.DOTALL,
        ):
            table = norm_ident(match.group(1))
            if table in tables:
                for action in split_top_level(match.group(2)):
                    _apply_alter_action(tables[table], action)

    return tables


def _check_insert_tail(
    rel: Path, table: str, table_cols: dict[str, tuple[bool, bool]], stmt_tail: str
) -> list[str]:
    errors: list[str] = []
    for conflict_m in re.finditer(r"\bON\s+CONFLICT\s*\(([^)]+)\)", stmt_tail, re.IGNORECASE):
        errors.extend(
            f"{rel}: ON CONFLICT on {table} names missing column {norm_ident(raw)!r}"
            for raw in conflict_m.group(1).split(",")
            if norm_ident(raw) not in table_cols
        )

    errors.extend(
        f"{rel}: EXCLUDED.{col} on {table} names missing column {col!r}"
        for excl_m in re.finditer(r"\bEXCLUDED\.([\w\"]+)", stmt_tail, re.IGNORECASE)
        if (col := norm_ident(excl_m.group(1))) not in table_cols
    )

    upd_m = re.search(r"\bDO\s+UPDATE\s+SET\s+(.*)$", stmt_tail, re.IGNORECASE | re.DOTALL)
    if upd_m:
        for assignment in split_top_level(upd_m.group(1)):
            col = norm_ident(assignment.split("=", 1)[0].strip())
            if col and col not in table_cols:
                errors.append(f"{rel}: DO UPDATE SET on {table} names missing column {col!r}")

    return errors


def check_seed_file(path: Path, schema: dict[str, dict[str, tuple[bool, bool]]]) -> list[str]:
    errors: list[str] = []
    rel = path.relative_to(REPO_ROOT)
    sql = strip_sql_comments(path.read_text(encoding="utf-8"))

    for match in re.finditer(
        r"\bINSERT\s+INTO\s+([\w.\"]+)\s*\(([^)]+)\)",
        sql,
        re.IGNORECASE,
    ):
        table = norm_ident(match.group(1))
        insert_cols = [norm_ident(c) for c in match.group(2).split(",") if c.strip()]
        if table not in schema:
            errors.append(f"{rel}: table {table!r} does not exist after migrations")
            continue

        table_cols = schema[table]
        errors.extend(
            f"{rel}: INSERT into {table} names missing column {col!r}"
            for col in insert_cols
            if col not in table_cols
        )

        required = {c for c, (nn, hd) in table_cols.items() if nn and not hd}
        errors.extend(
            f"{rel}: INSERT into {table} omits NOT NULL column {col!r} (no default)"
            for col in sorted(required - set(insert_cols))
        )

        stmt_end = sql.find(";", match.end())
        stmt_tail = sql[match.end() : stmt_end if stmt_end != -1 else len(sql)]
        errors.extend(_check_insert_tail(rel, table, table_cols, stmt_tail))

    return errors


def main() -> int:
    schema = build_schema(MIGRATIONS_DIR)
    if not schema:
        sys.stderr.write("ERROR: parsed empty schema from migrations\n")
        return 1

    seed_files: list[Path] = []
    for seed_dir in SEED_DIRS:
        if seed_dir.is_dir():
            seed_files.extend(sorted(seed_dir.glob("*.sql")))

    if not seed_files:
        sys.stderr.write("ERROR: no seed SQL files found\n")
        return 1

    errors: list[str] = []
    for path in seed_files:
        errors.extend(check_seed_file(path, schema))

    if errors:
        for err in errors:
            sys.stdout.write(f"FAIL: {err}\n")
        return 1

    sys.stdout.write(f"OK: {len(seed_files)} seed file(s) match {len(schema)} migrated table(s)\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
