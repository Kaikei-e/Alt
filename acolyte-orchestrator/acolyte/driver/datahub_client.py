"""Connect-RPC client factory for alt-data-hub.

Speaks ``services.datahub.v1.DataHubService`` over mTLS: acolyte-orchestrator
presents the leaf pki-agent writes into /certs, alt-data-hub verifies it
against the shared CA and checks the CN against DATAHUB_ALLOWED_PEERS.

pyqwest bakes the certificate bytes into the transport at construction, so —
unlike the httpx path in acolyte.infra.mtls_client, which reloads into a
long-lived SSLContext — a rotated leaf only reaches the wire by rebuilding the
client. The rebuild is checked per call and happens at most once a day in
production.
"""

from __future__ import annotations

import ssl
from pathlib import Path

import structlog
from cryptography import x509
from cryptography.hazmat.primitives import serialization
from pyqwest import Client, HTTPTransport

from acolyte.gen.proto.services.datahub.v1.datahub_connect import DataHubServiceClient

logger = structlog.get_logger(__name__)


def _verify_material(cert: bytes, key: bytes, ca: bytes) -> None:
    """Check the exact bytes the transport will receive; every failure is an ``ssl.SSLError``."""
    try:
        leaf = x509.load_pem_x509_certificate(cert)
        private_key = serialization.load_pem_private_key(key, password=None)
    except (ValueError, TypeError) as exc:
        msg = f"certificate or private key is not usable PEM (an encrypted key is not supported): {exc}"
        raise ssl.SSLError(msg) from exc
    if leaf.public_key() != private_key.public_key():
        msg = "private key does not match the certificate"
        raise ssl.SSLError(msg)
    try:
        ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT).load_verify_locations(cadata=ca.decode("ascii"))
    except UnicodeDecodeError as exc:
        msg = "CA bundle is not PEM"
        raise ssl.SSLError(msg) from exc


class DataHubClientFactory:
    """Owns one DataHubServiceClient and rebuilds it when the leaf rotates."""

    def __init__(
        self,
        *,
        base_url: str,
        cert_file: str,
        key_file: str,
        ca_file: str,
        timeout_ms: int = 30_000,
    ) -> None:
        self._base_url = base_url.rstrip("/")
        self._cert_file = cert_file
        self._key_file = key_file
        self._ca_file = ca_file
        self._timeout_ms = timeout_ms
        self._cert_mtime = 0.0
        self._key_mtime = 0.0
        self._client: DataHubServiceClient | None = None

    def open(self) -> None:
        """Read the certificate material and build the client.

        Raises ``OSError`` (``ssl.SSLError`` for a key that does not match the
        certificate or a CA bundle without certificates) when the material is
        unreadable or unusable.

        Construction reads nothing, because the leaf may not exist until
        in-process enrollment has run.
        """
        self._record_mtimes()
        self._client = self._build()

    def get(self) -> DataHubServiceClient:
        if self._client is None:
            msg = "DataHubClientFactory.get() called before open(); the lifespan must open it after enrollment"
            raise RuntimeError(msg)
        self._maybe_rebuild()
        return self._client

    def _build(self) -> DataHubServiceClient:
        tls_cert = Path(self._cert_file).read_bytes()
        tls_key = Path(self._key_file).read_bytes()
        tls_ca_cert = Path(self._ca_file).read_bytes()
        _verify_material(tls_cert, tls_key, tls_ca_cert)
        transport = HTTPTransport(use_system_dns=True, tls_cert=tls_cert, tls_key=tls_key, tls_ca_cert=tls_ca_cert)
        return DataHubServiceClient(
            self._base_url,
            proto_json=True,
            timeout_ms=self._timeout_ms,
            http_client=Client(transport=transport),
        )

    def _record_mtimes(self) -> None:
        try:
            self._cert_mtime = Path(self._cert_file).stat().st_mtime
            self._key_mtime = Path(self._key_file).stat().st_mtime
        except OSError:
            # Best effort — the next _maybe_rebuild stat retries.
            pass

    def _maybe_rebuild(self) -> None:
        try:
            cert_mtime = Path(self._cert_file).stat().st_mtime
            key_mtime = Path(self._key_file).stat().st_mtime
        except OSError:
            return
        if cert_mtime <= self._cert_mtime and key_mtime <= self._key_mtime:
            return
        try:
            rebuilt = self._build()
        except (OSError, ValueError) as exc:
            # Half-written file mid-rotation: keep serving the old client and
            # leave the recorded mtimes alone so the next call retries.
            logger.warning("datahub_client_rebuild_failed", error=str(exc))
            return
        self._client = rebuilt
        self._cert_mtime = cert_mtime
        self._key_mtime = key_mtime
        logger.info("datahub_client_rebuilt_after_cert_rotation")
