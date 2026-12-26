"""Background health checker for OpenAI-compatible remote LLM targets."""

from __future__ import annotations

import asyncio
import contextlib
import json
import logging
import time
from collections.abc import Callable
from http import HTTPStatus
from typing import Any

import aiohttp

from news_creator.config.distributed_be_config import RemoteTarget
from news_creator.gateway import dispatch_metrics
from news_creator.gateway.bounded_body import read_bounded_text

logger = logging.getLogger(__name__)

MAX_MODELS_RESPONSE_BYTES = 1 * 1024 * 1024


def _noop_log(*_args: object, **_kwargs: object) -> None:
    return None


class RemoteHealthChecker:
    """Periodic `/v1/models` health checker and in-flight slot tracker for remote targets."""

    MAX_COOLDOWN_SECONDS = 900

    def __init__(  # noqa: PLR0913 - constructor injection of targets and probe parameters
        self,
        targets: list[RemoteTarget],
        interval_seconds: int = 30,
        cooldown_seconds: int = 60,
        timeout_seconds: int = 10,
        unhealthy_threshold: int = 2,
        *,
        max_cooldown_seconds: int = MAX_COOLDOWN_SECONDS,
    ) -> None:
        if unhealthy_threshold < 1:
            msg = f"unhealthy_threshold must be >= 1, got {unhealthy_threshold}"
            raise ValueError(msg)
        self._targets = list(targets)
        self._interval_seconds = interval_seconds
        self._cooldown_seconds = cooldown_seconds
        self._max_cooldown_seconds = max(cooldown_seconds, max_cooldown_seconds)
        self._timeout_seconds = timeout_seconds
        self._unhealthy_threshold = unhealthy_threshold
        self._session: aiohttp.ClientSession | None = None
        self._task: asyncio.Task[None] | None = None

        self._states: dict[RemoteTarget, dict[str, Any]] = {}
        self._targets_by_base_url: dict[str, list[RemoteTarget]] = {}
        for target in self._targets:
            self._states[target] = {
                "healthy": False,
                "busy": False,
                "last_checked": None,
                "last_healthy": 0.0,
                "last_assigned": 0.0,
                "last_completed": None,
                "in_flight_count": 0,
                "consecutive_failures": 0,
                "probe_failures": 0,
                "dispatch_failures": 0,
                "cooldown_until": 0.0,
                "logged_unhealthy": False,
            }
            self._targets_by_base_url.setdefault(target.base_url, []).append(target)

    def acquire_idle_target(
        self, fits: Callable[[RemoteTarget], bool]
    ) -> RemoteTarget | None:
        """Reserve the longest-idle healthy target where `fits(target)` is True.

        A target whose last dispatch failed is tried only when no other target is free.
        """
        now = time.monotonic()
        idle_fitting = [
            target
            for target in self._targets
            if (
                self._states[target]["healthy"]
                and now >= self._states[target]["cooldown_until"]
                and not self._states[target]["busy"]
                and self._states[target]["in_flight_count"] == 0
                and fits(target)
            )
        ]
        if not idle_fitting:
            return None

        chosen = min(
            idle_fitting,
            key=lambda target: (
                self._states[target]["dispatch_failures"] > 0,
                self._states[target]["last_completed"] is not None,
                self._states[target]["last_completed"] or 0.0,
                self._targets.index(target),
            ),
        )
        state = self._states[chosen]
        state["busy"] = True
        state["in_flight_count"] += 1
        state["last_assigned"] = now
        return chosen

    def release_target(self, target: RemoteTarget) -> None:
        """Release a previously reserved target without affecting health."""
        state = self._states.get(target)
        if state is None:
            return
        state["busy"] = False
        state["in_flight_count"] = max(0, state["in_flight_count"] - 1)

    def mark_success(self, target: RemoteTarget) -> None:
        """Release a target after successful generation and record completion time."""
        state = self._states.get(target)
        if state is None:
            return
        self.release_target(target)
        state["last_completed"] = time.monotonic()
        if state["dispatch_failures"] > 0:
            logger.info(
                "Remote target %s (%s) recovered after %d failed dispatches",
                target.base_url,
                target.model,
                state["dispatch_failures"],
            )
        state["dispatch_failures"] = 0
        state["probe_failures"] = 0
        state["consecutive_failures"] = 0
        state["cooldown_until"] = 0.0

    def mark_failure(self, target: RemoteTarget, *, reason: str = "error") -> None:
        """Immediately mark a target unhealthy after a dispatch failure."""
        state = self._states.get(target)
        if state is None:
            return
        now = time.monotonic()
        self.release_target(target)
        state["healthy"] = False
        state["dispatch_failures"] += 1
        state["consecutive_failures"] += 1
        state["last_checked"] = now
        backoff = min(
            self._cooldown_seconds * (2 ** (state["dispatch_failures"] - 1)),
            self._max_cooldown_seconds,
        )
        state["cooldown_until"] = now + float(backoff)
        dispatch_metrics.record_cooldown(remote_url=target.base_url, reason=reason)
        logger.warning(
            "Remote target %s (%s) excluded for %ds (reason=%s, failed dispatches=%d)",
            target.base_url,
            target.model,
            backoff,
            reason,
            state["dispatch_failures"],
            extra={
                "remote_url": target.base_url,
                "model": target.model,
                "reason": reason,
            },
        )

    def status(self) -> list[dict[str, Any]]:
        """Return state of all targets for health and queue status endpoints."""
        result: list[dict[str, Any]] = []
        for target in self._targets:
            state = self._states[target]
            result.append(
                {
                    "url": target.base_url,
                    "base_url": target.base_url,
                    "model": target.model,
                    "num_ctx": target.num_ctx,
                    "healthy": state["healthy"] and state["dispatch_failures"] == 0,
                    "busy": state["busy"],
                    "last_checked": (
                        0.0 if state["last_checked"] is None else state["last_checked"]
                    ),
                    "last_healthy": state["last_healthy"],
                    "last_assigned": state["last_assigned"],
                    "last_completed": (
                        0.0
                        if state["last_completed"] is None
                        else state["last_completed"]
                    ),
                    "in_flight_count": state["in_flight_count"],
                    "consecutive_failures": state["consecutive_failures"],
                }
            )
        return result

    def _effective_cooldown(self, target: RemoteTarget) -> float:
        state = self._states[target]
        failures = max(
            1, int(state.get("probe_failures", 0)) - self._unhealthy_threshold + 1
        )
        backoff = self._cooldown_seconds * (2 ** (failures - 1))
        return float(min(backoff, self._max_cooldown_seconds))

    def _should_probe_target(self, target: RemoteTarget, now: float) -> bool:
        state = self._states[target]
        if now < state["cooldown_until"]:
            return False
        last_checked = state["last_checked"]
        if last_checked is None:
            return True
        elapsed = now - last_checked
        if state["healthy"]:
            return elapsed >= self._interval_seconds
        return elapsed >= self._effective_cooldown(target)

    def _record_probe_failure(
        self,
        target: RemoteTarget,
        now: float,
        reason: str,
        *,
        always_warn: bool = False,
    ) -> Callable[..., None]:
        state = self._states[target]
        if state["in_flight_count"] > 0 or state["busy"]:
            # Bifrost queues /v1/models behind in-flight chat completions with a 5s deadline.
            state["last_checked"] = now
            logger.debug(
                "Remote health check probe result ignored for busy target %s (%s): %s",
                target.base_url,
                target.model,
                reason,
                extra={
                    "remote_url": target.base_url,
                    "model": target.model,
                    "reason": reason,
                },
            )
            return _noop_log
        state["probe_failures"] += 1
        state["consecutive_failures"] += 1
        state["last_checked"] = now
        if state["healthy"] and state["probe_failures"] < self._unhealthy_threshold:
            return logger.debug
        state["healthy"] = False
        state["probe_failures"] = max(
            state["probe_failures"], self._unhealthy_threshold
        )
        if always_warn:
            state["logged_unhealthy"] = True
            return logger.warning
        log_fn = logger.debug if state.get("logged_unhealthy") else logger.warning
        state["logged_unhealthy"] = True
        return log_fn

    def _record_http_failure(
        self,
        base_url: str,
        probed_targets: list[RemoteTarget],
        now: float,
        status: int,
    ) -> None:
        for target in probed_targets:
            log_fn = self._record_probe_failure(target, now, f"http {status}")
            log_fn(
                "Remote health check failed: HTTP %d from %s",
                status,
                base_url,
                extra={
                    "remote_url": base_url,
                    "model": target.model,
                    "status": status,
                },
            )

    def _decode_models_list(
        self,
        base_url: str,
        probed_targets: list[RemoteTarget],
        now: float,
        text: str,
    ) -> list[Any] | None:
        try:
            payload = json.loads(text)
        except json.JSONDecodeError as err:
            for target in probed_targets:
                log_fn = self._record_probe_failure(
                    target, now, "non-json", always_warn=True
                )
                log_fn(
                    "Remote health check received non-JSON 200 response from %s: %s",
                    base_url,
                    err,
                    extra={"remote_url": base_url, "model": target.model},
                )
            return None

        data_list = payload.get("data") if isinstance(payload, dict) else None
        if not isinstance(data_list, list):
            for target in probed_targets:
                log_fn = self._record_probe_failure(
                    target, now, "missing data list", always_warn=True
                )
                log_fn(
                    "Remote health check response from %s missing 'data' list",
                    base_url,
                    extra={"remote_url": base_url, "model": target.model},
                )
            return None
        return data_list

    def _update_targets_from_models(
        self,
        base_url: str,
        probed_targets: list[RemoteTarget],
        available_ids: set[str],
        now: float,
    ) -> None:
        for target in probed_targets:
            state = self._states[target]
            if target.model in available_ids:
                state["last_checked"] = now
                had_failures = not state["healthy"] and (
                    state.get("consecutive_failures", 0) > 0
                    or state.get("logged_unhealthy", False)
                )
                state["healthy"] = True
                state["last_healthy"] = now
                state["probe_failures"] = 0
                state["consecutive_failures"] = state["dispatch_failures"]
                state["logged_unhealthy"] = False
                # A router can list a dead upstream from its last-known models.
                if state["dispatch_failures"] > 0:
                    logger.debug(
                        "Remote target %s (%s) is listed; it recovers by answering a dispatch",
                        base_url,
                        target.model,
                    )
                elif had_failures:
                    logger.info(
                        "Remote target %s (%s) recovered and is healthy",
                        base_url,
                        target.model,
                    )
                else:
                    logger.debug(
                        "Remote target %s (%s) healthy",
                        base_url,
                        target.model,
                    )
            else:
                log_fn = self._record_probe_failure(target, now, "missing model")
                log_fn(
                    "Remote %s missing required model %s (has: %s)",
                    base_url,
                    target.model,
                    sorted(available_ids),
                    extra={
                        "remote_url": base_url,
                        "model": target.model,
                        "models": sorted(available_ids),
                    },
                )

    def _require_session(self) -> aiohttp.ClientSession:
        if self._session is None:
            msg = "Session not initialized"
            raise RuntimeError(msg)
        return self._session

    async def _probe_base_url(self, base_url: str, targets: list[RemoteTarget]) -> None:
        now = time.monotonic()
        probed_targets = [
            target
            for target in targets
            if now >= self._states[target]["cooldown_until"]
        ]
        models_url = f"{base_url.rstrip('/')}/v1/models"

        try:
            session = self._require_session()
            async with session.get(models_url, allow_redirects=False) as response:
                if response.status != HTTPStatus.OK:
                    self._record_http_failure(
                        base_url, probed_targets, now, response.status
                    )
                    return

                text = await read_bounded_text(response, MAX_MODELS_RESPONSE_BYTES)
                data_list = self._decode_models_list(
                    base_url, probed_targets, now, text
                )
                if data_list is None:
                    return

                available_ids: set[str] = {
                    item_id
                    for item in data_list
                    if isinstance(item, dict)
                    and isinstance((item_id := item.get("id")), str)
                }
                self._update_targets_from_models(
                    base_url, probed_targets, available_ids, now
                )

        except Exception as err:  # noqa: BLE001 - one target's probe failure must not stop the others
            for target in probed_targets:
                log_fn = self._record_probe_failure(target, now, type(err).__name__)
                log_fn(
                    "Remote health check error for %s: %s",
                    base_url,
                    err,
                    extra={
                        "remote_url": base_url,
                        "model": target.model,
                        "error_type": type(err).__name__,
                    },
                )

    async def _check_all(self) -> None:
        now = time.monotonic()
        for base_url, targets in self._targets_by_base_url.items():
            due_targets = [t for t in targets if self._should_probe_target(t, now)]
            if due_targets:
                await self._probe_base_url(base_url, due_targets)

    async def _loop(self) -> None:
        try:
            while True:
                await asyncio.sleep(self._interval_seconds)
                try:
                    await self._check_all()
                except Exception:
                    logger.exception(
                        "Unexpected error in remote health checker probe cycle"
                    )
        except asyncio.CancelledError:
            logger.info("Remote health checker background task cancelled")

    async def start(self) -> None:
        timeout = aiohttp.ClientTimeout(
            total=self._timeout_seconds,
            connect=5,
        )
        self._session = aiohttp.ClientSession(timeout=timeout)
        try:
            await self._check_all()
        except Exception:
            logger.exception("Initial remote health check probe failed during start")
        self._task = asyncio.create_task(self._loop())
        logger.info(
            "Remote health checker started",
            extra={
                "targets": [t.key for t in self._targets],
                "interval": self._interval_seconds,
                "cooldown": self._cooldown_seconds,
                "unhealthy_threshold": self._unhealthy_threshold,
            },
        )

    async def stop(self) -> None:
        if self._task is not None:
            self._task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await self._task
            self._task = None

        if self._session is not None and not self._session.closed:
            await self._session.close()
            self._session = None

        logger.info("Remote health checker stopped")
