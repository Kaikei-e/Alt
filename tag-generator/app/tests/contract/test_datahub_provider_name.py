"""Pin ADR-001092: tag-generator's DataHubService consumer pact declares provider alt-data-hub.

Parses ``test_datahub_consumer.py`` with ``ast`` so running this test never
invokes Pact FFI or deletes/writes any pact JSON file.
"""

from __future__ import annotations

import ast
from pathlib import Path

CONSUMER_TEST_FILE = Path(__file__).resolve().parent / "test_datahub_consumer.py"
_PACT_MIN_POSITIONAL_ARGS = 2


def _string_consts(tree: ast.Module) -> dict[str, str]:
    consts: dict[str, str] = {}
    for node in tree.body:
        if isinstance(node, ast.Assign) and len(node.targets) == 1:
            target = node.targets[0]
            if (
                isinstance(target, ast.Name)
                and isinstance(node.value, ast.Constant)
                and isinstance(node.value.value, str)
            ):
                consts[target.id] = node.value.value
    return consts


def _resolve_str(node: ast.AST, consts: dict[str, str]) -> str | None:
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return node.value
    if isinstance(node, ast.Name):
        return consts.get(node.id)
    return None


def test_datahub_consumer_declares_alt_data_hub_provider() -> None:
    tree = ast.parse(CONSUMER_TEST_FILE.read_text(encoding="utf-8"))
    consts = _string_consts(tree)

    pact_calls: list[tuple[str | None, str | None]] = [
        (_resolve_str(node.args[0], consts), _resolve_str(node.args[1], consts))
        for node in ast.walk(tree)
        if (
            isinstance(node, ast.Call)
            and isinstance(node.func, ast.Name)
            and node.func.id == "Pact"
            and len(node.args) >= _PACT_MIN_POSITIONAL_ARGS
        )
    ]

    assert pact_calls, "expected at least one Pact(consumer, provider) call in test_datahub_consumer.py"
    for consumer, provider in pact_calls:
        assert consumer == "tag-generator", f"unexpected consumer {consumer!r}"
        assert provider == "alt-data-hub", (
            f"test_datahub_consumer.py declares provider {provider!r}, want 'alt-data-hub' (ADR-001092)"
        )


def test_datahub_consumer_targets_alt_data_hub_pact_file() -> None:
    tree = ast.parse(CONSUMER_TEST_FILE.read_text(encoding="utf-8"))
    consts = _string_consts(tree)

    pact_file_suffix: str | None = None
    for node in tree.body:
        if isinstance(node, ast.Assign) and len(node.targets) == 1:
            target = node.targets[0]
            if (
                isinstance(target, ast.Name)
                and target.id == "PACT_FILE"
                and isinstance(node.value, ast.BinOp)
                and isinstance(node.value.op, ast.Div)
            ):
                pact_file_suffix = _resolve_str(node.value.right, consts)

    assert pact_file_suffix == "tag-generator-alt-data-hub.json", (
        f"PACT_FILE targets {pact_file_suffix!r}, want 'tag-generator-alt-data-hub.json' (ADR-001092)"
    )
