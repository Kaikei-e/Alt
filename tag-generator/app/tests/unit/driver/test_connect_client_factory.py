"""Tests for connect_client_factory module."""

from __future__ import annotations

import json
import os
import shutil
import ssl
import subprocess
import threading
from collections.abc import Iterator
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

import pytest

from tag_generator.driver.connect_article_fetcher import ConnectArticleFetcher
from tag_generator.driver.connect_client_factory import (
    _ReloadingBackendClient,
    create_article_fetcher_and_inserter,
    create_backend_client,
)
from tag_generator.driver.connect_tag_inserter import ConnectTagInserter
from tag_generator.gen.proto.services.datahub.v1 import datahub_pb2
from tag_generator.gen.proto.services.datahub.v1.datahub_connect import DataHubServiceClientSync


def _run_openssl(*args: str) -> None:
    openssl = shutil.which("openssl")
    if openssl is None:
        msg = "openssl executable not found"
        raise FileNotFoundError(msg)
    subprocess.run([openssl, *args], check=True, capture_output=True)  # noqa: S603 - fixed argv built in this test


def _write_test_pki(dir_path: Path, cn: str) -> tuple[Path, Path, Path]:
    """Generate a throwaway leaf cert + key + CA bundle via openssl.

    We use a self-signed leaf (acting as its own CA for test purposes) so the
    PEM shapes match what pki-agent produces on disk.
    """
    cert_path = dir_path / f"{cn}-cert.pem"
    key_path = dir_path / f"{cn}-key.pem"
    ca_path = dir_path / "ca.pem"

    _run_openssl(
        "req",
        "-x509",
        "-newkey",
        "rsa:2048",
        "-keyout",
        str(key_path),
        "-out",
        str(cert_path),
        "-days",
        "1",
        "-nodes",
        "-subj",
        f"/CN={cn}",
    )
    # For tests, reuse the same cert as CA bundle — the reloading client
    # doesn't validate chain semantics, only that all three files are
    # readable and produce a valid SyncHTTPTransport.
    ca_path.write_bytes(cert_path.read_bytes())
    return cert_path, key_path, ca_path


class TestCreateBackendClient:
    """Tests for the create_backend_client factory function.

    Authentication to the backend is now established at the TLS transport
    layer (mTLS); the factory returns an empty auth headers dict — the only
    invariant asserted is that the client is constructed correctly.
    """

    def test_returns_none_when_url_not_set(self) -> None:
        """Returns None when BACKEND_API_MTLS_URL is not set."""
        with patch.dict(os.environ, {}, clear=True):
            result = create_backend_client()
        assert result is None

    def test_returns_none_when_url_empty(self) -> None:
        """Returns None when BACKEND_API_MTLS_URL is empty string."""
        with patch.dict(os.environ, {"BACKEND_API_MTLS_URL": ""}, clear=True):
            result = create_backend_client()
        assert result is None

    def test_returns_client_when_url_set(self) -> None:
        """Returns (client, headers) tuple when BACKEND_API_MTLS_URL is set."""
        env = {"BACKEND_API_MTLS_URL": "http://stub-backend:9000"}
        with patch.dict(os.environ, env, clear=True):
            result = create_backend_client()

        assert result is not None
        client, headers = result

        assert isinstance(client, DataHubServiceClientSync)
        assert isinstance(headers, dict)
        assert "X-Service-Token" not in headers

    def test_auth_headers_always_empty(self) -> None:
        """No X-Service-Token is ever added; auth is transport-layer."""
        env = {"BACKEND_API_MTLS_URL": "http://stub-backend:9000"}
        with patch.dict(os.environ, env, clear=True):
            result = create_backend_client()

        assert result is not None
        _, headers = result
        assert "X-Service-Token" not in headers

    @pytest.mark.parametrize(
        "env",
        [
            {"MTLS_ENFORCE": "true"},
            {"MTLS_ENFORCE": "true", "BACKEND_API_MTLS_URL": ""},
        ],
    )
    def test_raises_when_mtls_enforce_true_and_mtls_url_unset_or_empty(self, env: dict[str, str]) -> None:
        """Fails closed with RuntimeError when MTLS_ENFORCE=true and BACKEND_API_MTLS_URL is unset or empty."""
        with (
            patch.dict(os.environ, env, clear=True),
            pytest.raises(RuntimeError, match="BACKEND_API_MTLS_URL is unset"),
        ):
            create_backend_client()

    @pytest.mark.parametrize(
        "missing_var",
        ["MTLS_CERT_FILE", "MTLS_KEY_FILE", "MTLS_CA_FILE"],
    )
    def test_raises_when_mtls_enforce_true_and_cert_files_missing(self, missing_var: str) -> None:
        """Fails closed with RuntimeError when any of MTLS_CERT_FILE/KEY_FILE/CA_FILE is unset."""
        env = {
            "MTLS_ENFORCE": "true",
            "BACKEND_API_MTLS_URL": "https://alt-backend:9443",
            "MTLS_CERT_FILE": "/certs/cert.pem",
            "MTLS_KEY_FILE": "/certs/key.pem",
            "MTLS_CA_FILE": "/certs/ca.pem",
        }
        del env[missing_var]
        with (
            patch.dict(os.environ, env, clear=True),
            pytest.raises(RuntimeError, match="MTLS_CERT_FILE/KEY_FILE/CA_FILE not fully set"),
        ):
            create_backend_client()

    def test_returns_reloading_client_when_mtls_enforce_and_all_env_set(self, tmp_path: Path) -> None:
        """Returns (_ReloadingBackendClient, headers) when MTLS_ENFORCE=true and all env vars are configured."""
        cert, key, ca = _write_test_pki(tmp_path, "tag-generator")
        env = {
            "MTLS_ENFORCE": "true",
            "BACKEND_API_MTLS_URL": "https://alt-backend:9443",
            "MTLS_CERT_FILE": str(cert),
            "MTLS_KEY_FILE": str(key),
            "MTLS_CA_FILE": str(ca),
        }
        with patch.dict(os.environ, env, clear=True):
            result = create_backend_client()

        assert result is not None
        client, headers = result
        assert isinstance(client, _ReloadingBackendClient)
        assert headers == {}


class TestReloadingBackendClient:
    """Tests for the mTLS cert hot-reload behaviour of _ReloadingBackendClient."""

    def test_rebuilds_inner_client_when_mtime_advances(self, tmp_path: Path) -> None:
        cert, key, ca = _write_test_pki(tmp_path, "tag-generator")
        rc = _ReloadingBackendClient(
            base_url="https://alt-backend:9443",
            cert_file=str(cert),
            key_file=str(key),
            ca_file=str(ca),
            timeout_ms=1000,
        )
        first_inner = rc._inner

        # Rotate: overwrite with fresh material + bump mtime.
        new_cert, new_key, _ = _write_test_pki(tmp_path, "tag-generator")
        cert.write_bytes(new_cert.read_bytes())
        key.write_bytes(new_key.read_bytes())
        future = rc._cert_mtime + 2.0
        os.utime(cert, (future, future))
        os.utime(key, (future, future))

        rc._maybe_reload()

        assert rc._inner is not first_inner, "reloading client must construct a fresh inner on cert rotation"

    def test_keeps_previous_inner_on_transient_read_failure(self, tmp_path: Path) -> None:
        cert, key, ca = _write_test_pki(tmp_path, "tag-generator")
        rc = _ReloadingBackendClient(
            base_url="https://alt-backend:9443",
            cert_file=str(cert),
            key_file=str(key),
            ca_file=str(ca),
            timeout_ms=1000,
        )
        original = rc._inner

        # Truncate and bump mtime — next rebuild should fail internally and
        # leave the original client intact.
        cert.write_bytes(b"not a pem")
        future = rc._cert_mtime + 2.0
        os.utime(cert, (future, future))

        rc._maybe_reload()

        assert rc._inner is original, "rebuild failure must keep the previously-good inner client"

    def test_forwards_attribute_access_to_inner(self, tmp_path: Path) -> None:
        cert, key, ca = _write_test_pki(tmp_path, "tag-generator")
        rc = _ReloadingBackendClient(
            base_url="https://alt-backend:9443",
            cert_file=str(cert),
            key_file=str(key),
            ca_file=str(ca),
            timeout_ms=1000,
        )
        # DataHubServiceClientSync exposes `base_url` as a positional constructor
        # arg; the underlying ConnectClientSync stores it on
        # `_base_url`. Rather than depending on internal field names, we just
        # assert that __getattr__ routes an unknown-to-proxy attribute to the
        # inner client by checking a known method's callability.
        with pytest.raises(AttributeError):
            _ = rc.this_attribute_should_not_exist_anywhere

        # Positive path: an attribute that only exists on the wrapped
        # DataHubServiceClientSync (never defined on the proxy itself)
        # must resolve to a bound method of that same inner
        # instance -- proving __getattr__ actually forwards rather than
        # merely failing closed on unknown names.
        bound_close = rc.close
        assert bound_close.__self__ is rc._inner


class TestCreateArticleFetcherAndInserter:
    """Tests for create_article_fetcher_and_inserter composition-root helper."""

    def test_raises_runtime_error_when_client_is_none(self) -> None:
        """Raises RuntimeError when create_backend_client returns None."""
        with (
            patch.dict(os.environ, {}, clear=True),
            pytest.raises(RuntimeError, match="Backend API client could not be created"),
        ):
            create_article_fetcher_and_inserter()

    def test_returns_fetcher_and_inserter_when_client_created(self) -> None:
        """Returns (ConnectArticleFetcher, ConnectTagInserter) tuple when client is available."""
        env = {"BACKEND_API_MTLS_URL": "http://stub-backend:9000"}
        with patch.dict(os.environ, env, clear=True):
            fetcher, inserter = create_article_fetcher_and_inserter()

        assert isinstance(fetcher, ConnectArticleFetcher)
        assert isinstance(inserter, ConnectTagInserter)


class TestBackendAPIMTLSURLOnly:
    """Ensure BACKEND_API_URL is no longer read as a fallback and BACKEND_API_MTLS_URL is the sole target."""

    def test_backend_api_url_alone_returns_none_when_mtls_not_enforced(self) -> None:
        env = {"MTLS_ENFORCE": "false", "BACKEND_API_URL": "http://alt-backend:9102"}
        with patch.dict(os.environ, env, clear=True):
            result = create_backend_client()
        assert result is None

    def test_raises_when_mtls_enforce_true_and_only_backend_api_url_set(self) -> None:
        env = {"MTLS_ENFORCE": "true", "BACKEND_API_URL": "http://alt-backend:9102"}
        with (
            patch.dict(os.environ, env, clear=True),
            pytest.raises(RuntimeError, match="BACKEND_API_MTLS_URL"),
        ):
            create_backend_client()

    def test_ignores_leftover_backend_api_url_when_mtls_enforced(self, tmp_path: Path) -> None:
        cert, key, ca = _write_test_pki(tmp_path, "tag-generator")
        env = {
            "MTLS_ENFORCE": "true",
            "BACKEND_API_MTLS_URL": "https://alt-data-hub:9443",
            "BACKEND_API_URL": "http://alt-backend:9102",
            "MTLS_CERT_FILE": str(cert),
            "MTLS_KEY_FILE": str(key),
            "MTLS_CA_FILE": str(ca),
        }
        with patch.dict(os.environ, env, clear=True):
            result = create_backend_client()

        assert result is not None
        client, headers = result
        assert isinstance(client, _ReloadingBackendClient)
        assert client._base_url == "https://alt-data-hub:9443"
        assert headers == {}

    def test_rejects_plaintext_mtls_url_when_mtls_enforced(self, tmp_path: Path) -> None:
        cert, key, ca = _write_test_pki(tmp_path, "tag-generator")
        env = {
            "MTLS_ENFORCE": "true",
            "BACKEND_API_MTLS_URL": "http://alt-backend:9102",
            "MTLS_CERT_FILE": str(cert),
            "MTLS_KEY_FILE": str(key),
            "MTLS_CA_FILE": str(ca),
        }
        with (
            patch.dict(os.environ, env, clear=True),
            pytest.raises(RuntimeError, match="https://"),
        ):
            create_backend_client()

    def test_uses_backend_api_mtls_url_when_mtls_not_enforced(self) -> None:
        env = {"MTLS_ENFORCE": "false", "BACKEND_API_MTLS_URL": "http://stub-backend"}
        with patch.dict(os.environ, env, clear=True):
            result = create_backend_client()

        assert result is not None
        client, headers = result
        assert isinstance(client, DataHubServiceClientSync)
        assert headers == {}

    def test_uses_backend_api_mtls_url_and_ignores_leftover_backend_api_url(self) -> None:
        env = {
            "MTLS_ENFORCE": "false",
            "BACKEND_API_MTLS_URL": "http://stub-backend",
            "BACKEND_API_URL": "http://alt-backend:9102",
        }
        with (
            patch.dict(os.environ, env, clear=True),
            patch(
                "tag_generator.driver.connect_client_factory.DataHubServiceClientSync",
                wraps=DataHubServiceClientSync,
            ) as mock_cls,
        ):
            result = create_backend_client()

        assert result is not None
        client, headers = result
        assert isinstance(client, DataHubServiceClientSync)
        assert mock_cls.call_args.args[0] == "http://stub-backend"
        assert headers == {}


# Field 2047, length-delimited, one byte: a field no generated client knows.
_UNKNOWN_FIELD = b"\xfa\x7f\x01x"


class _NewerDataHub(BaseHTTPRequestHandler):
    """Answers GetArticleContent in the caller's format, with a field the caller was not generated with."""

    def do_POST(self) -> None:
        self.rfile.read(int(self.headers.get("Content-Length", "0")))
        content_type = self.headers.get("Content-Type", "")
        if content_type == "application/proto":
            article = datahub_pb2.GetArticleContentResponse(article_id="art-1", title="Title", content="Body")
            payload = article.SerializeToString() + _UNKNOWN_FIELD
        else:
            payload = json.dumps(
                {"articleId": "art-1", "title": "Title", "content": "Body", "addedLater": "x"}
            ).encode()
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_request(self, code: int | str = "-", size: int | str = "-") -> None:
        return


@contextmanager
def _newer_data_hub(tls: ssl.SSLContext | None = None) -> Iterator[int]:
    server = ThreadingHTTPServer(("127.0.0.1", 0), _NewerDataHub)
    if tls is not None:
        server.socket = tls.wrap_socket(server.socket, server_side=True)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield server.server_address[1]
    finally:
        server.shutdown()
        server.server_close()
        thread.join()


def _write_loopback_pki(dir_path: Path) -> tuple[Path, Path, Path]:
    """A CA and one localhost certificate it signed, used by both ends of the connection."""
    ca, ca_key = dir_path / "ca.pem", dir_path / "ca-key.pem"
    cert, key = dir_path / "cert.pem", dir_path / "key.pem"
    new_cert = ("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1")
    _run_openssl(*new_cert, "-keyout", str(ca_key), "-out", str(ca), "-subj", "/CN=test-ca")
    _run_openssl(
        *new_cert,
        *("-keyout", str(key), "-out", str(cert), "-subj", "/CN=tag-generator"),
        *("-CA", str(ca), "-CAkey", str(ca_key)),
        *("-addext", "subjectAltName=DNS:localhost", "-addext", "basicConstraints=critical,CA:FALSE"),
    )
    return cert, key, ca


class TestAnswerFromNewerDataHub:
    """alt-data-hub may add response fields before this service is rebuilt; the article must still be read."""

    def _fetch(self, env: dict[str, str]) -> dict[str, object] | None:
        with patch.dict(os.environ, env, clear=True):
            created = create_backend_client()
        assert created is not None
        client, headers = created
        return ConnectArticleFetcher(client, headers).fetch_article_by_id(None, "art-1")

    def test_article_is_read_over_plaintext(self) -> None:
        with _newer_data_hub() as port:
            article = self._fetch({"BACKEND_API_MTLS_URL": f"http://127.0.0.1:{port}"})

        assert article is not None
        assert (article["id"], article["title"], article["content"]) == ("art-1", "Title", "Body")

    def test_article_is_read_over_mtls(self, tmp_path: Path) -> None:
        cert, key, ca = _write_loopback_pki(tmp_path)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        tls.load_verify_locations(ca)
        tls.verify_mode = ssl.CERT_REQUIRED

        with _newer_data_hub(tls) as port:
            article = self._fetch(
                {
                    "MTLS_ENFORCE": "true",
                    "BACKEND_API_MTLS_URL": f"https://localhost:{port}",
                    "MTLS_CERT_FILE": str(cert),
                    "MTLS_KEY_FILE": str(key),
                    "MTLS_CA_FILE": str(ca),
                }
            )

        assert article is not None
        assert (article["id"], article["title"], article["content"]) == ("art-1", "Title", "Body")
