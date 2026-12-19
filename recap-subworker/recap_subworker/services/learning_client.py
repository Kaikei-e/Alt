"""HTTP client for dispatching genre learning summaries to recap-worker."""

from __future__ import annotations

import asyncio
import os
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import httpx
import structlog

from ..domain.errors import LearningClientTimeoutError
from ..infra.path_validation import ALLOWED_BASE_DIRS, validate_path

# Per-stage httpx timeout budget. connect is kept short so an unreachable
# recap-worker surfaces quickly; read absorbs slow downstream Bayesian
# optimization bursts; write/pool are modest constants.
# Total budget is bounded by an outer asyncio.timeout() at the call site.
_CONNECT_TIMEOUT_SECONDS = 2.0
_WRITE_TIMEOUT_SECONDS = 10.0
_POOL_TIMEOUT_SECONDS = 5.0


def validate_weights_path(
    weights_path: str | Path | None,
    base_dirs: list[Path] | None = None,
) -> Path | None:
    """Validate an optional weights_path against allowed base directories (CWE-22)."""
    if weights_path is None:
        return None
    raw = str(weights_path).strip()
    if not raw:
        return None
    return validate_path(raw, base_dirs=base_dirs or ALLOWED_BASE_DIRS)


def _build_timeout(read_timeout_seconds: float) -> httpx.Timeout:
    return httpx.Timeout(
        connect=_CONNECT_TIMEOUT_SECONDS,
        read=read_timeout_seconds,
        write=_WRITE_TIMEOUT_SECONDS,
        pool=_POOL_TIMEOUT_SECONDS,
    )


@dataclass
class LearningClient:
    """Simple wrapper around an httpx AsyncClient."""

    base_url: str
    timeout_seconds: float
    _client: httpx.AsyncClient
    _mtls_reloader: Any = field(default=None)

    @classmethod
    def create(cls, base_url: str, timeout_seconds: float) -> LearningClient:
        # Enforce a floor on the read stage so the connect < read invariant
        # holds even if a caller passes a tiny budget.
        read_timeout = max(timeout_seconds, _CONNECT_TIMEOUT_SECONDS + 0.5)
        from recap_subworker.app.infra.admin_auth import (  # noqa: PLC0415 - deferred import from app.infra to avoid circular dependency with app.container
            load_admin_auth_config,
        )
        from recap_subworker.app.infra.mtls_client import (  # noqa: PLC0415 - deferred import from app.infra to avoid circular dependency with app.container
            SslContextReloader,
            build_ssl_context,
        )

        ssl_ctx = build_ssl_context()
        reloader = None
        if ssl_ctx is not None:
            reloader = SslContextReloader(
                ssl_ctx,
                os.environ["MTLS_CERT_FILE"],
                os.environ["MTLS_KEY_FILE"],
            )
        # recap-worker guards /admin/genre-learning with the same
        # recap_admin_token secret this service's own /admin/* routes
        # require. Reuse load_admin_auth_config() instead of a second env
        # lookup so ADMIN_AUTH=disabled / ADMIN_TOKEN_FILE semantics can't
        # drift between the inbound guard and this outbound call.
        admin_auth = load_admin_auth_config()
        headers = (
            {"Authorization": f"Bearer {admin_auth.token}"}
            if admin_auth.token is not None
            else None
        )
        client = httpx.AsyncClient(
            timeout=_build_timeout(read_timeout),
            verify=ssl_ctx if ssl_ctx is not None else True,
            headers=headers,
        )
        sanitized = base_url.rstrip("/")
        return cls(
            base_url=sanitized,
            timeout_seconds=read_timeout,
            _client=client,
            _mtls_reloader=reloader,
        )

    async def send_learning_payload(self, payload: dict[str, Any]) -> httpx.Response:
        logger = structlog.get_logger(__name__)

        # Pick up any cert rotation done by pki-agent before opening a new
        # TLS session. The reloader is a cheap stat + conditional reload.
        if self._mtls_reloader is not None:
            self._mtls_reloader.maybe_reload()

        # base_url is already a complete URL (e.g., https://recap-worker:9443/admin/genre-learning)
        endpoint = self.base_url
        logger.debug(
            "sending POST request",
            endpoint=endpoint,
            timeout_seconds=self.timeout_seconds,
        )
        # Outer asyncio budget: double the read budget so a misbehaving
        # peer is cancelled even if the per-stage timeouts collude.
        outer_budget = self.timeout_seconds * 2.0
        try:
            async with asyncio.timeout(outer_budget):
                response = await self._client.post(endpoint, json=payload)
            logger.debug(
                "received response",
                status_code=response.status_code,
                endpoint=endpoint,
            )
            response.raise_for_status()
        except (TimeoutError, httpx.TimeoutException) as exc:
            logger.error(  # noqa: TRY400 - expected timeout path; raises LearningClientTimeoutError without noisy traceback
                "learning client timed out",
                endpoint=endpoint,
                outer_budget_seconds=outer_budget,
                error_type=type(exc).__name__,
            )
            msg = f"{endpoint} exceeded {outer_budget:.1f}s budget"
            raise LearningClientTimeoutError(msg) from exc
        except httpx.HTTPStatusError as exc:
            logger.error(  # noqa: TRY400 - expected HTTP status error; status and snippet logged without noisy traceback
                "HTTP error response",
                status_code=exc.response.status_code,
                endpoint=endpoint,
                response_text=exc.response.text[:500] if exc.response.text else None,
            )
            raise
        except httpx.RequestError as exc:
            logger.error(  # noqa: TRY400 - expected request error; error type logged without noisy traceback
                "HTTP request error",
                error=str(exc),
                error_type=type(exc).__name__,
                endpoint=endpoint,
            )
            raise
        else:
            return response

    async def close(self) -> None:
        await self._client.aclose()
