"""Report generation needs alt-data-hub regardless of the notification switch."""

from __future__ import annotations

from pathlib import Path

import pytest
from pydantic import ValidationError

from acolyte.config.settings import Settings

EXPECTED_TIMEOUT_MS = 4500


@pytest.fixture(autouse=True)
def _base_env(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("ACOLYTE_DB_DSN", "postgresql://test:test@localhost/test")
    monkeypatch.setenv("NOTIFICATIONS_ENABLED", "false")


def _mtls(tmp_path: Path, monkeypatch: pytest.MonkeyPatch) -> None:
    for name, env in (("c.pem", "MTLS_CERT_FILE"), ("k.pem", "MTLS_KEY_FILE"), ("ca.pem", "MTLS_CA_FILE")):
        path = tmp_path / name
        path.write_text("x")
        monkeypatch.setenv(env, str(path))


def test_missing_datahub_url_fails_even_with_notifications_off(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("DATAHUB_URL", "")
    with pytest.raises(RuntimeError, match="DATAHUB_URL"):
        Settings().resolve_datahub_config()


def test_unset_client_certificate_path_fails(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.setenv("DATAHUB_URL", "https://alt-data-hub:9443")
    _mtls(tmp_path, monkeypatch)
    monkeypatch.setenv("MTLS_KEY_FILE", "")
    with pytest.raises(RuntimeError, match="MTLS_KEY_FILE"):
        Settings().resolve_datahub_config()


def test_resolved_config_carries_connection_material(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.setenv("DATAHUB_URL", "https://alt-data-hub:9443/")
    _mtls(tmp_path, monkeypatch)

    cfg = Settings().resolve_datahub_config()

    assert cfg.datahub_url == "https://alt-data-hub:9443"
    assert cfg.cert_file.endswith("c.pem")


def test_certificate_files_are_not_required_to_exist_at_config_time(
    monkeypatch: pytest.MonkeyPatch, tmp_path: Path
) -> None:
    """Enrollment writes the leaf after import, so only the paths are validated here."""
    monkeypatch.setenv("DATAHUB_URL", "https://alt-data-hub:9443")
    monkeypatch.setenv("MTLS_CERT_FILE", str(tmp_path / "later-cert.pem"))
    monkeypatch.setenv("MTLS_KEY_FILE", str(tmp_path / "later-key.pem"))
    monkeypatch.setenv("MTLS_CA_FILE", str(tmp_path / "later-ca.pem"))

    assert Settings().resolve_datahub_config().cert_file.endswith("later-cert.pem")


def test_timeout_is_carried_from_settings(monkeypatch: pytest.MonkeyPatch, tmp_path: Path) -> None:
    monkeypatch.setenv("DATAHUB_URL", "https://alt-data-hub:9443")
    monkeypatch.setenv("DATAHUB_TIMEOUT_MS", "4500")
    _mtls(tmp_path, monkeypatch)

    assert Settings().resolve_datahub_config().timeout_ms == EXPECTED_TIMEOUT_MS


@pytest.mark.parametrize(
    ("env", "value"),
    [
        ("ARTICLE_FETCH_CONCURRENCY", "0"),
        ("ARTICLE_BODY_MAX_CHARS", "0"),
        ("DATAHUB_TIMEOUT_MS", "0"),
        ("QUOTE_MAX_CHARS", "-1"),
        ("QUOTE_PREAMBLE_MAX_CHARS", "0"),
        ("QUOTE_MIN_CHARS", "0"),
        ("QUOTE_FALLBACK_MIN_CHARS", "0"),
        ("QUOTE_MAX_SYMBOL_RATIO", "1.5"),
        ("QUOTE_MAX_SYMBOL_RATIO", "-0.1"),
    ],
)
def test_invalid_numeric_settings_fail_at_startup(monkeypatch: pytest.MonkeyPatch, env: str, value: str) -> None:
    monkeypatch.setenv(env, value)
    with pytest.raises(ValidationError):
        Settings()
