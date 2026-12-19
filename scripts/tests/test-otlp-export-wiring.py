#!/usr/bin/env python3
"""Static compose checks for OTLP HTTP export wiring and removal of dangling :4317.

Run:
    python3 scripts/tests/test-otlp-export-wiring.py
"""

from __future__ import annotations

import ast
import pathlib
import re
import unittest

import yaml

REPO_ROOT = pathlib.Path(__file__).resolve().parents[2]
COMPOSE_DIR = REPO_ROOT / "compose"


def _load_compose(name: str) -> dict:
    raw = (COMPOSE_DIR / name).read_text(encoding="utf-8")
    # Strip Compose YAML override tags so PyYAML safe_load can parse overlays cleanly.
    cleaned = raw.replace("!override", "").replace("!reset", "")
    return yaml.safe_load(cleaned) or {}


def _env_map(service: dict) -> dict[str, str]:
    env = service.get("environment") or {}
    if isinstance(env, dict):
        return {str(k): "" if v is None else str(v) for k, v in env.items()}
    out: dict[str, str] = {}
    for item in env:
        key, _, value = str(item).partition("=")
        out[key] = value
    return out


class TestOTLPExportWiring(unittest.TestCase):
    def test_rask_log_aggregator_has_no_dangling_otlp_grpc_4317(self) -> None:
        """rask-log-aggregator only serves HTTP :9600 and OTLP HTTP :4318; no compose file may declare :4317."""
        logging_compose = _load_compose("logging.yaml")
        agg_env = _env_map(logging_compose["services"]["rask-log-aggregator"])
        self.assertNotIn(
            "OTLP_GRPC_PORT",
            agg_env,
            "compose/logging.yaml must not declare unused OTLP_GRPC_PORT (aggregator does not listen on 4317)",
        )
        self.assertEqual(agg_env.get("OTLP_HTTP_PORT"), "4318")

        offenders: list[str] = []
        for path in sorted(COMPOSE_DIR.glob("*.yaml")):
            data = _load_compose(path.name)
            for svc_name, svc in (data.get("services") or {}).items():
                if not isinstance(svc, dict):
                    continue
                for k, v in _env_map(svc).items():
                    if "4317" in v or k == "OTLP_GRPC_PORT":
                        offenders.append(f"{path.name}:{svc_name}:{k}={v}")
        self.assertEqual(
            offenders,
            [],
            f"Found dangling OTLP gRPC :4317 configuration in compose: {offenders}",
        )

    def test_mq_hub_prod_compose_configures_otlp_endpoint_and_rask_ingest_token(self) -> None:
        """compose/mq.yaml must provide both OTLP HTTP endpoint and rask_ingest_token Bearer secret for mq-hub."""
        mq_compose = _load_compose("mq.yaml")
        mq_hub = mq_compose["services"]["mq-hub"]
        env = _env_map(mq_hub)
        secrets = mq_hub.get("secrets") or []

        self.assertEqual(
            env.get("OTEL_EXPORTER_OTLP_ENDPOINT"),
            "http://rask-log-aggregator:4318",
        )
        self.assertEqual(env.get("OTEL_SERVICE_NAME"), "mq-hub")
        self.assertEqual(
            env.get("RASK_INGEST_TOKEN_FILE"),
            "/run/secrets/rask_ingest_token",
            "compose/mq.yaml must set RASK_INGEST_TOKEN_FILE for mq-hub OTLP Bearer auth",
        )
        self.assertIn(
            "rask_ingest_token",
            secrets,
            "compose/mq.yaml must mount rask_ingest_token secret into mq-hub",
        )

    def test_tag_generator_prod_compose_configures_otlp_and_staging_is_explicit(self) -> None:
        """Production tag-generator configures OTLP+Bearer; staging must explicitly disable OTel or mount the secret."""
        workers_compose = _load_compose("workers.yaml")
        prod_tg = workers_compose["services"]["tag-generator"]
        prod_env = _env_map(prod_tg)
        self.assertEqual(
            prod_env.get("OTEL_EXPORTER_OTLP_ENDPOINT"),
            "http://rask-log-aggregator:4318",
        )
        self.assertEqual(
            prod_env.get("RASK_INGEST_TOKEN_FILE"),
            "/run/secrets/rask_ingest_token",
        )
        self.assertIn("rask_ingest_token", prod_tg.get("secrets") or [])

        staging_compose = _load_compose("compose.staging.yaml")
        staging_tg = staging_compose["services"]["tag-generator"]
        staging_env = _env_map(staging_tg)
        staging_secrets = staging_tg.get("secrets") or []
        explicitly_disabled = staging_env.get("OTEL_ENABLED", "").lower() == "false"
        has_token_wired = (
            bool(staging_env.get("RASK_INGEST_TOKEN_FILE"))
            and "rask_ingest_token" in staging_secrets
        )
        self.assertTrue(
            explicitly_disabled or has_token_wired,
            "compose/compose.staging.yaml tag-generator must explicitly set OTEL_ENABLED=false or mount rask_ingest_token",
        )

    def test_tag_generator_dockerfile_entrypoint_wires_otel_provider(self) -> None:
        """The script launched by Dockerfile.tag-generator CMD must call init_otel_provider and setup_logging."""
        dockerfile = (REPO_ROOT / "tag-generator" / "Dockerfile.tag-generator").read_text(
            encoding="utf-8"
        )
        match = re.search(r'^\s*CMD\s+\["python",\s*"([^"]+)"\]', dockerfile, re.MULTILINE)
        self.assertIsNotNone(match, "Could not locate python CMD entrypoint in Dockerfile.tag-generator")
        assert match is not None
        entrypoint_name = match.group(1)

        entrypoint_path = REPO_ROOT / "tag-generator" / "app" / entrypoint_name
        tree = ast.parse(entrypoint_path.read_text(encoding="utf-8"), filename=str(entrypoint_path))
        called_names: set[str] = set()
        for node in ast.walk(tree):
            if isinstance(node, ast.Call):
                if isinstance(node.func, ast.Name):
                    called_names.add(node.func.id)
                elif isinstance(node.func, ast.Attribute):
                    called_names.add(node.func.attr)

        self.assertIn(
            "init_otel_provider",
            called_names,
            f"Dockerfile.tag-generator CMD ({entrypoint_name}) never calls init_otel_provider()",
        )
        self.assertIn(
            "setup_logging",
            called_names,
            f"Dockerfile.tag-generator CMD ({entrypoint_name}) never calls setup_logging(enable_otel=True)",
        )


if __name__ == "__main__":
    unittest.main()
