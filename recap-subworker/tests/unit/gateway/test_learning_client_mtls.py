"""mTLS endpoint and SSLContext wiring for LearningClient (ADR-001075)."""

from __future__ import annotations

import ssl
from pathlib import Path
from types import SimpleNamespace

import httpx
import pytest

from recap_subworker.app.infra import mtls_client
from recap_subworker.infra.config import Settings
from recap_subworker.services.learning_client import LearningClient

EXPECTED_LEARNING_URL = "https://recap-worker:9443/admin/genre-learning"


def test_default_recap_worker_learning_url_uses_mtls_listener(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    monkeypatch.delenv("RECAP_SUBWORKER_RECAP_WORKER_LEARNING_URL", raising=False)

    settings = Settings(_env_file=None)

    assert settings.recap_worker_learning_url == EXPECTED_LEARNING_URL


def test_create_passes_mtls_ssl_context_for_mtls_learning_url(
    tmp_path: Path,
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    cert_path = tmp_path / "svc-cert.pem"
    key_path = tmp_path / "svc-key.pem"
    cert_path.write_text("", encoding="utf-8")
    key_path.write_text("", encoding="utf-8")

    ssl_ctx = ssl.create_default_context(ssl.Purpose.SERVER_AUTH)
    monkeypatch.setenv("ADMIN_AUTH", "disabled")
    monkeypatch.delenv("ADMIN_TOKEN_FILE", raising=False)
    monkeypatch.setenv("MTLS_CERT_FILE", str(cert_path))
    monkeypatch.setenv("MTLS_KEY_FILE", str(key_path))
    monkeypatch.setattr(mtls_client, "build_ssl_context", lambda: ssl_ctx)

    captured: dict[str, object] = {}

    def _fake_async_client(**kwargs: object) -> SimpleNamespace:
        captured.update(kwargs)
        return SimpleNamespace()

    monkeypatch.setattr(httpx, "AsyncClient", _fake_async_client)

    client = LearningClient.create(EXPECTED_LEARNING_URL, timeout_seconds=5.0)

    assert client.base_url == EXPECTED_LEARNING_URL
    assert captured["verify"] is ssl_ctx
    assert client._mtls_reloader is not None
