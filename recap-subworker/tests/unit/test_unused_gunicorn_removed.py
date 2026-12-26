"""Ensure unused gunicorn configuration stays removed (ADR-001149)."""

from __future__ import annotations

from pathlib import Path

from recap_subworker.infra.config import Settings

GUNICORN_FIELDS = (
    "gunicorn_workers",
    "gunicorn_max_requests",
    "gunicorn_max_requests_jitter",
    "gunicorn_worker_timeout",
    "gunicorn_graceful_timeout",
)


def test_gunicorn_settings_and_conf_removed() -> None:
    for field_name in GUNICORN_FIELDS:
        assert field_name not in Settings.model_fields, f"{field_name} should be removed"

    gunicorn_conf = (
        Path(__file__).resolve().parents[2]
        / "recap_subworker"
        / "infra"
        / "gunicorn_conf.py"
    )
    assert not gunicorn_conf.exists(), f"{gunicorn_conf} should be removed"
