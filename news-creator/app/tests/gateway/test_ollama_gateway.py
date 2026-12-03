"""Tests for Ollama Gateway with semaphore-based request queuing."""

import asyncio
import contextlib
import gc
import logging
from collections.abc import AsyncGenerator, AsyncIterator
from typing import Any
from unittest.mock import AsyncMock, Mock, patch

import pytest

from news_creator.config.config import NewsCreatorConfig
from news_creator.domain.errors import PreemptedException, QueueFullError
from news_creator.domain.models import LLMGenerateResponse
from news_creator.gateway.ollama_gateway import OllamaGateway


@pytest.fixture
def mock_config() -> Mock:
    """Create a mock config for testing."""
    config = Mock(spec=NewsCreatorConfig)
    config.llm_service_url = "http://localhost:11434"
    config.model_name = "test-model"
    config.llm_timeout_seconds = 60
    config.llm_keep_alive = -1
    config.llm = Mock(inference_service_token=None)
    config.ollama_request_concurrency = 1
    config.oom_detection_enabled = False
    config.model_routing_enabled = False
    # Hybrid scheduling config
    config.scheduling_rt_reserved_slots = 1
    config.scheduling_aging_threshold_seconds = 60.0
    config.scheduling_aging_boost = 0.5
    # Preemption settings
    config.scheduling_preemption_enabled = True
    config.scheduling_preemption_wait_threshold_seconds = 2.0
    # Priority promotion and guaranteed bandwidth settings
    config.scheduling_priority_promotion_threshold_seconds = 600.0
    config.scheduling_guaranteed_be_ratio = 5
    config.max_queue_depth = 0
    config.scheduling_rt_mode = "fifo"
    config.scheduling_aging_sweep_interval_releases = 8
    config.llm_num_ctx = 4096
    config.is_base_model_name = Mock(return_value=False)
    config.is_bucket_model_name = Mock(return_value=False)
    config.get_keep_alive_for_model = Mock(return_value=-1)
    config.get_llm_options.return_value = {
        "num_ctx": 4096,
        "num_predict": 500,
        "temperature": 0.2,
        "num_gpu": 99,
    }
    return config


@pytest.fixture
def mock_driver() -> AsyncMock:
    """Create a mock OllamaDriver for testing."""
    driver = AsyncMock()
    driver.initialize = AsyncMock()
    driver.cleanup = AsyncMock()
    driver.generate = AsyncMock(
        return_value={
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 100,
            "eval_count": 50,
            "total_duration": 1000000,
        }
    )
    driver.list_tags = AsyncMock(return_value={"models": []})
    return driver


@pytest.mark.asyncio
async def test_semaphore_queues_requests(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that semaphore properly queues concurrent requests."""
    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Track when each request starts processing
        processing_times = []
        call_count = [0]

        async def delayed_generate(payload: dict[str, Any]) -> dict[str, Any]:
            """Simulate a slow Ollama response."""
            call_count[0] += 1
            processing_times.append(call_count[0])
            await asyncio.sleep(0.1)  # Simulate processing time
            return {
                "response": f"Response {call_count[0]}",
                "model": "test-model",
                "done": True,
                "prompt_eval_count": 100,
                "eval_count": 50,
                "total_duration": 1000000,
            }

        mock_driver.generate = delayed_generate

        # Send 3 concurrent requests
        prompts = [
            "<|turn>user\nPrompt 1<turn|>\n<|turn>model\n",
            "<|turn>user\nPrompt 2<turn|>\n<|turn>model\n",
            "<|turn>user\nPrompt 3<turn|>\n<|turn>model\n",
        ]
        start_time = asyncio.get_event_loop().time()
        results = await asyncio.gather(*(gateway.generate(p) for p in prompts))
        end_time = asyncio.get_event_loop().time()

        # All requests should complete
        assert len(results) == len(prompts)
        assert all(isinstance(r, LLMGenerateResponse) for r in results)

        # With concurrency=1, requests should be processed sequentially
        # Total time should be at least 0.3 seconds (3 requests * 0.1s each)
        min_sequential_duration_seconds = 0.25
        assert end_time - start_time >= min_sequential_duration_seconds  # Allow margin

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_semaphore_allows_concurrent_requests_when_configured(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that semaphore allows concurrent requests when concurrency > 1."""
    mock_config.ollama_request_concurrency = 2
    # Set RT reserved to 0 so all slots are available for BE (low priority) requests
    mock_config.scheduling_rt_reserved_slots = 0

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        call_count = [0]

        async def delayed_generate(payload: dict[str, Any]) -> dict[str, Any]:
            """Simulate a slow Ollama response."""
            call_count[0] += 1
            await asyncio.sleep(0.1)  # Simulate processing time
            return {
                "response": f"Response {call_count[0]}",
                "model": "test-model",
                "done": True,
                "prompt_eval_count": 100,
                "eval_count": 50,
                "total_duration": 1000000,
            }

        mock_driver.generate = delayed_generate

        # Send 3 concurrent requests with concurrency=2
        prompts = [
            "<|turn>user\nPrompt 1<turn|>\n<|turn>model\n",
            "<|turn>user\nPrompt 2<turn|>\n<|turn>model\n",
            "<|turn>user\nPrompt 3<turn|>\n<|turn>model\n",
        ]
        start_time = asyncio.get_event_loop().time()
        results = await asyncio.gather(*(gateway.generate(p) for p in prompts))
        end_time = asyncio.get_event_loop().time()

        # All requests should complete
        assert len(results) == len(prompts)
        assert all(isinstance(r, LLMGenerateResponse) for r in results)

        # With concurrency=2, first 2 should run in parallel, then the 3rd
        # Total time should be around 0.2 seconds (2 batches: 0.1s + 0.1s)
        max_parallel_duration_seconds = 0.3
        assert end_time - start_time < max_parallel_duration_seconds

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_semaphore_defaults_to_one(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that semaphore defaults to concurrency=1 when not configured."""
    # Don't set ollama_request_concurrency
    mock_config.ollama_request_concurrency = 1

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Verify HybridPrioritySemaphore is created with total_slots=1
        assert gateway._semaphore._total_slots == 1
        assert gateway._semaphore._rt_reserved == 1  # RT reserved from config

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_semaphore_fifo_order(mock_config: Mock, mock_driver: AsyncMock) -> None:
    """Test that semaphore processes requests in FIFO (First In First Out) order."""
    mock_config.ollama_request_concurrency = 1
    mock_config.model_routing_enabled = False
    mock_config.oom_detection_enabled = False
    mock_config.llm_num_ctx = 4096
    mock_config.is_base_model_name = Mock(return_value=False)
    mock_config.is_bucket_model_name = Mock(return_value=False)
    mock_config.get_keep_alive_for_model = Mock(return_value=-1)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Track the order in which requests start processing (acquire semaphore)
        processing_order = []
        lock = asyncio.Lock()

        async def delayed_generate_with_tracking(
            payload: dict[str, Any], request_id: int
        ) -> dict[str, Any]:
            """Simulate a slow Ollama response and track processing order."""
            async with lock:
                processing_order.append(request_id)
            await asyncio.sleep(0.05)  # Simulate processing time
            return {
                "response": f"Response {request_id}",
                "model": "test-model",
                "done": True,
                "prompt_eval_count": 100,
                "eval_count": 50,
                "total_duration": 1000000,
            }

        # Create a closure to track request IDs
        request_counter = [0]

        async def tracked_generate(payload: dict[str, Any]) -> dict[str, Any]:
            request_counter[0] += 1
            request_id = request_counter[0]
            return await delayed_generate_with_tracking(payload, request_id)

        mock_driver.generate = tracked_generate

        # Send 5 requests concurrently using gather
        # They will be queued in the order they are created
        tasks = [
            gateway.generate("<|turn>user\nPrompt 1<turn|>\n<|turn>model\n"),
            gateway.generate("<|turn>user\nPrompt 2<turn|>\n<|turn>model\n"),
            gateway.generate("<|turn>user\nPrompt 3<turn|>\n<|turn>model\n"),
            gateway.generate("<|turn>user\nPrompt 4<turn|>\n<|turn>model\n"),
            gateway.generate("<|turn>user\nPrompt 5<turn|>\n<|turn>model\n"),
        ]

        # Execute all tasks concurrently
        results = await asyncio.gather(*tasks, return_exceptions=True)

        # All requests should complete successfully
        assert len(results) == len(tasks)
        assert all(not isinstance(r, Exception) for r in results)

        # Verify FIFO order: requests should be processed in the order they were submitted
        # Note: This test verifies that asyncio.Semaphore maintains FIFO order
        # If the semaphore doesn't guarantee FIFO, this test may fail
        assert len(processing_order) == len(tasks), (
            f"Expected {len(tasks)} processed requests, got {len(processing_order)}"
        )

        # Check if processing order matches submission order (FIFO)
        # With concurrency=1, requests should be processed strictly in order
        expected_order = [1, 2, 3, 4, 5]
        is_fifo = processing_order == expected_order

        # At minimum, verify that all requests were processed
        assert set(processing_order) == set(expected_order), (
            f"All requests should be processed. Got: {processing_order}"
        )

        # Assert FIFO order - this will fail if asyncio.Semaphore doesn't guarantee FIFO
        assert is_fifo, (
            f"FIFO order not guaranteed by asyncio.Semaphore. "
            f"Processing order: {processing_order}, Expected: {expected_order}. "
            f"Consider implementing a FIFO-guaranteed semaphore if strict ordering is required."
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_high_priority_bypasses_low_priority_queue(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that high priority requests use the high priority queue."""
    mock_config.ollama_request_concurrency = 1

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Verify high priority parameter is handled
        result = await gateway.generate(
            "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", priority="high"
        )

        assert isinstance(result, LLMGenerateResponse)
        assert result.response == "Test response"

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_low_priority_default(mock_config: Mock, mock_driver: AsyncMock) -> None:
    """Test that default priority is low."""
    mock_config.ollama_request_concurrency = 1

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Default priority should be low
        result = await gateway.generate(
            "<|turn>user\nTest prompt<turn|>\n<|turn>model\n"
        )

        assert isinstance(result, LLMGenerateResponse)
        assert result.response == "Test response"

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_ttft_metrics_logged_with_cold_start_warning(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Test that TTFT metrics are logged with cold start warning when load_duration > 0.1s."""
    caplog.set_level(logging.WARNING)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Simulate cold start with load_duration = 2 seconds (2 billion nanoseconds)
        cold_start_response = {
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 500,
            "eval_count": 100,
            "total_duration": 3_000_000_000,  # 3 seconds total
            "load_duration": 2_000_000_000,  # 2 seconds load time (cold start)
            "prompt_eval_duration": 500_000_000,  # 0.5 seconds prefill
            "eval_duration": 500_000_000,  # 0.5 seconds decode
        }
        mock_driver.generate = AsyncMock(return_value=cold_start_response)

        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        # Verify cold start warning was logged
        warning_records = [r for r in caplog.records if r.levelno == logging.WARNING]
        cold_start_warnings = [
            r
            for r in warning_records
            if "cold start" in r.message.lower() or "COLD_START" in r.message
        ]
        assert len(cold_start_warnings) >= 1, (
            "Cold start warning should be logged when load_duration > 0.1s"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_ttft_metrics_logged_without_cold_start_warning(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Test that no cold start warning is logged when model is hot (load_duration < 0.1s)."""
    caplog.set_level(logging.WARNING)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Simulate hot model with minimal load_duration
        hot_response = {
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 500,
            "eval_count": 100,
            "total_duration": 600_000_000,  # 0.6 seconds total
            "load_duration": 1_000_000,  # 0.001 seconds (hot)
            "prompt_eval_duration": 300_000_000,  # 0.3 seconds prefill
            "eval_duration": 300_000_000,  # 0.3 seconds decode
        }
        mock_driver.generate = AsyncMock(return_value=hot_response)

        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        # Verify no cold start warning was logged
        warning_records = [r for r in caplog.records if r.levelno == logging.WARNING]
        cold_start_warnings = [
            r
            for r in warning_records
            if "cold start" in r.message.lower() or "COLD_START" in r.message
        ]
        assert len(cold_start_warnings) == 0, (
            "No cold start warning should be logged when load_duration < 0.1s"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_ttft_breakdown_logged(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """TTFT breakdown must still be logged in a structured format, but at
    DEBUG (not INFO) -- it fires unconditionally on every non-streaming round
    trip, so at INFO it multiplies log volume by every chunk/reduce call in a
    large hierarchical job. DEBUG keeps it available without the routine
    per-round-trip cost at the default INFO level.
    """
    caplog.set_level(logging.DEBUG)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Simulate response with all timing metrics
        response_with_timing = {
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 500,
            "eval_count": 100,
            "total_duration": 1_500_000_000,  # 1.5 seconds total
            "load_duration": 100_000_000,  # 0.1 seconds load
            "prompt_eval_duration": 400_000_000,  # 0.4 seconds prefill
            "eval_duration": 1_000_000_000,  # 1.0 seconds decode
        }
        mock_driver.generate = AsyncMock(return_value=response_with_timing)

        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        # Verify TTFT breakdown is logged at DEBUG level
        debug_records = [r for r in caplog.records if r.levelno == logging.DEBUG]
        ttft_logs = [
            r
            for r in debug_records
            if "ttft" in r.message.lower() or "TTFT" in r.message
        ]
        assert len(ttft_logs) >= 1, "TTFT breakdown should be logged at DEBUG"

        # Verify the TTFT log contains expected components
        ttft_log = ttft_logs[0]
        assert "load_duration" in ttft_log.message.lower() or hasattr(
            ttft_log, "load_duration_s"
        )
        assert "prompt_eval" in ttft_log.message.lower() or hasattr(
            ttft_log, "prompt_eval_duration_s"
        )

        # Must NOT also appear at INFO -- that's the whole point of the change
        info_ttft_logs = [
            r
            for r in caplog.records
            if r.levelno == logging.INFO
            and ("ttft" in r.message.lower() or "TTFT" in r.message)
        ]
        assert len(info_ttft_logs) == 0, (
            "TTFT breakdown should no longer be logged at INFO level"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_generate_non_streaming_info_log_volume_bounded(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """A single successful non-streaming round trip (no cold-start, no slow
    decode, no model mismatch) must emit only a small, bounded number of
    INFO-level gateway log records. A large hierarchical job fans this out
    across dozens of round trips, so routine per-call INFO noise (TTFT
    breakdown, "generation completed", etc.) must live at DEBUG instead.
    """
    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Hot model, fast decode, matching model -- no conditional
        # warning/info logs should fire.
        response = {
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 500,
            "eval_count": 100,
            "total_duration": 1_500_000_000,
            "load_duration": 1_000_000,  # hot: well under cold-start threshold
            "prompt_eval_duration": 400_000_000,
            "eval_duration": 500_000_000,  # 200 tok/s decode: not slow
        }
        mock_driver.generate = AsyncMock(return_value=response)

        # Only capture logging from the round trip itself, not gateway startup.
        caplog.clear()
        caplog.set_level(logging.INFO)
        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        info_records = [r for r in caplog.records if r.levelno == logging.INFO]
        max_info_records = 2
        assert len(info_records) <= max_info_records, (
            f"Expected at most {max_info_records} INFO records for a single clean non-streaming "
            f"round trip, got {len(info_records)}: "
            f"{[r.message for r in info_records]}"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_streaming_semaphore_acquired_before_iteration(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that semaphore is acquired BEFORE generator iteration starts (eager acquisition)."""
    mock_config.ollama_request_concurrency = 1

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        # Create a mock stream driver
        mock_stream_driver = AsyncMock()
        total_chunks = 3

        async def mock_generate_stream(
            payload: dict[str, Any],
        ) -> AsyncIterator[dict[str, Any]]:
            """Simulate streaming response."""
            for i in range(total_chunks):
                yield {
                    "response": f"chunk{i}",
                    "model": "test-model",
                    "done": i == total_chunks - 1,
                }

        mock_stream_driver.generate_stream = mock_generate_stream
        mock_stream_driver.initialize = AsyncMock()
        mock_stream_driver.cleanup = AsyncMock()

        with patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ):
            gateway = OllamaGateway(mock_config)
            await gateway.initialize()

            # Get initial semaphore state (streaming uses RT slots)
            initial_rt_available = gateway._semaphore._rt_available

            # Call generate with stream=True
            # This should acquire the semaphore IMMEDIATELY (before iteration)
            result = await gateway.generate(
                "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", stream=True
            )

            # Narrow union type: streaming returns AsyncIterator
            assert not isinstance(result, LLMGenerateResponse)
            generator: AsyncIterator[LLMGenerateResponse] = result

            # Verify semaphore was acquired (RT slots decreased since stream=True is high priority)
            assert gateway._semaphore._rt_available < initial_rt_available, (
                "Semaphore should be acquired before generator iteration"
            )

            # Consume the generator
            chunks = [chunk async for chunk in generator]

            # Verify semaphore was released after iteration
            assert gateway._semaphore._rt_available == initial_rt_available, (
                "Semaphore should be released after generator completes"
            )

            # Verify we got all chunks
            assert len(chunks) == total_chunks

            await gateway.cleanup()


@pytest.mark.asyncio
async def test_streaming_semaphore_released_on_early_termination(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that semaphore is released when generator is terminated early."""
    mock_config.ollama_request_concurrency = 1

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        # Create a mock stream driver
        mock_stream_driver = AsyncMock()

        async def mock_generate_stream(
            payload: dict[str, Any],
        ) -> AsyncIterator[dict[str, Any]]:
            """Simulate streaming response with many chunks."""
            for i in range(100):
                yield {
                    "response": f"chunk{i}",
                    "model": "test-model",
                    "done": False,
                }

        mock_stream_driver.generate_stream = mock_generate_stream
        mock_stream_driver.initialize = AsyncMock()
        mock_stream_driver.cleanup = AsyncMock()

        with patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ):
            gateway = OllamaGateway(mock_config)
            await gateway.initialize()

            # Get initial semaphore state (streaming uses RT slots)
            initial_rt_available = gateway._semaphore._rt_available

            # Call generate with stream=True
            result = await gateway.generate(
                "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", stream=True
            )

            # Narrow union type: streaming returns AsyncIterator
            assert not isinstance(result, LLMGenerateResponse)
            generator: AsyncIterator[LLMGenerateResponse] = result

            # Verify semaphore was acquired
            assert gateway._semaphore._rt_available < initial_rt_available

            # Consume only first 3 chunks then break (early termination)
            early_stop_chunks = 3
            chunks = []
            async for chunk in generator:
                chunks.append(chunk)
                if len(chunks) >= early_stop_chunks:
                    break

            # Close the generator explicitly (simulate early termination)
            # AsyncIterator has aclose() for cleanup
            if hasattr(generator, "aclose"):
                await generator.aclose()

            # Verify semaphore was released after early termination
            assert gateway._semaphore._rt_available == initial_rt_available, (
                "Semaphore should be released after early termination"
            )

            await gateway.cleanup()


@pytest.mark.asyncio
async def test_streaming_high_priority_immediate_acquisition(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Test that streaming (high priority) requests acquire semaphore immediately."""
    caplog.set_level(logging.INFO)

    mock_config.ollama_request_concurrency = 2
    mock_config.scheduling_rt_reserved_slots = 1  # 1 slot reserved for RT

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        mock_stream_driver = AsyncMock()

        async def mock_generate_stream(
            payload: dict[str, Any],
        ) -> AsyncIterator[dict[str, Any]]:
            await asyncio.sleep(0.1)  # Simulate some latency
            yield {"response": "done", "model": "test-model", "done": True}

        mock_stream_driver.generate_stream = mock_generate_stream
        mock_stream_driver.initialize = AsyncMock()
        mock_stream_driver.cleanup = AsyncMock()

        with patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ):
            gateway = OllamaGateway(mock_config)
            await gateway.initialize()

            # Call generate with stream=True
            result = await gateway.generate(
                "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", stream=True
            )

            # Narrow union type: streaming returns AsyncIterator
            assert not isinstance(result, LLMGenerateResponse)
            generator: AsyncIterator[LLMGenerateResponse] = result

            # Verify log shows HIGH PRIORITY acquisition
            info_records = [r for r in caplog.records if r.levelno == logging.INFO]
            high_priority_logs = [
                r
                for r in info_records
                if "HIGH PRIORITY" in r.message and "streaming generator" in r.message
            ]
            assert len(high_priority_logs) >= 1, (
                "Streaming requests should log HIGH PRIORITY semaphore acquisition"
            )

            # Consume the generator
            async for _ in generator:
                pass

            await gateway.cleanup()


@pytest.mark.asyncio
async def test_slow_generation_warning_uses_decode_speed(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Test that slow generation warning uses decode speed (eval_duration) not total_duration.

    Previously, tokens_per_second was calculated as eval_count / total_duration, which
    incorrectly included load_duration and prompt_eval_duration, leading to false positive
    warnings. The fix uses eval_count / eval_duration (decode speed) for accurate detection.
    """
    caplog.set_level(logging.WARNING)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Simulate response with:
        # - Fast decode speed: 70 tok/s (eval_count=70, eval_duration=1s)
        # - But slow total_duration due to load/prefill time
        # This should NOT trigger a slow generation warning
        normal_decode_response = {
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 2000,
            "eval_count": 70,  # 70 tokens generated
            "total_duration": 70_000_000_000,  # 70 seconds total (includes queue, load, prefill)
            "load_duration": 500_000_000,  # 0.5 seconds load
            "prompt_eval_duration": 68_500_000_000,  # 68.5 seconds prefill (large prompt)
            "eval_duration": 1_000_000_000,  # 1 second decode -> 70 tok/s (FAST!)
        }
        mock_driver.generate = AsyncMock(return_value=normal_decode_response)

        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        # Verify NO slow generation warning was logged
        # Old calculation: 70 tokens / 70 seconds = 1 tok/s -> would warn (WRONG)
        # New calculation: 70 tokens / 1 second = 70 tok/s -> no warning (CORRECT)
        warning_records = [r for r in caplog.records if r.levelno == logging.WARNING]
        slow_gen_warnings = [
            r for r in warning_records if "Slow LLM generation detected" in r.message
        ]
        assert len(slow_gen_warnings) == 0, (
            f"Should NOT warn when decode speed is fast (70 tok/s). "
            f"Found warnings: {[r.message for r in slow_gen_warnings]}"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_slow_generation_warning_triggers_on_slow_decode(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Test that slow generation warning triggers when decode speed is actually slow."""
    caplog.set_level(logging.WARNING)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Simulate response with truly slow decode speed: 10 tok/s
        # and sufficient eval_count (>= 20) to trigger warning
        slow_decode_response = {
            "response": "Test response",
            "model": "test-model",
            "done": True,
            "prompt_eval_count": 100,
            "eval_count": 30,  # 30 tokens generated (>= 20 threshold)
            "total_duration": 4_000_000_000,  # 4 seconds total
            "load_duration": 100_000_000,  # 0.1 seconds load
            "prompt_eval_duration": 900_000_000,  # 0.9 seconds prefill
            "eval_duration": 3_000_000_000,  # 3 seconds decode -> 10 tok/s (SLOW!)
        }
        mock_driver.generate = AsyncMock(return_value=slow_decode_response)

        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        # Verify slow generation warning WAS logged
        warning_records = [r for r in caplog.records if r.levelno == logging.WARNING]
        slow_gen_warnings = [
            r for r in warning_records if "Slow LLM generation detected" in r.message
        ]
        assert len(slow_gen_warnings) >= 1, (
            f"Should warn when decode speed is slow (10 tok/s). "
            f"Found warnings: {[r.message[:100] for r in warning_records]}"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_slow_generation_warning_skipped_for_short_eval_count(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Test that slow generation warning is skipped when eval_count is too low.

    Short generations (eval_count < 20) can have unstable speed measurements,
    so we skip the warning to avoid false positives from rerank/expand-query calls.
    """
    caplog.set_level(logging.WARNING)

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        # Simulate response with low eval_count (typical for rerank/expand-query)
        # Even if decode speed looks slow, we should NOT warn
        short_response = {
            "response": "yes",  # Short response
            "model": "test-model",
            "done": True,
            "done_reason": "stop",  # Stop token triggered early termination
            "prompt_eval_count": 100,
            "eval_count": 7,  # Only 7 tokens (< 20 threshold)
            "total_duration": 2_000_000_000,  # 2 seconds total
            "load_duration": 100_000_000,  # 0.1 seconds load
            "prompt_eval_duration": 1_200_000_000,  # 1.2 seconds prefill
            "eval_duration": 700_000_000,  # 0.7 seconds decode -> 10 tok/s
        }
        mock_driver.generate = AsyncMock(return_value=short_response)

        await gateway.generate("<|turn>user\nTest prompt<turn|>\n<|turn>model\n")

        # Verify NO slow generation warning was logged
        # Old behavior: would warn because 7 / 2 = 3.5 tok/s < 30
        # New behavior: skip warning because eval_count (7) < 20 threshold
        warning_records = [r for r in caplog.records if r.levelno == logging.WARNING]
        slow_gen_warnings = [
            r for r in warning_records if "Slow LLM generation detected" in r.message
        ]
        assert len(slow_gen_warnings) == 0, (
            f"Should NOT warn when eval_count is too low ({short_response['eval_count']} < 20). "
            f"Found warnings: {[r.message for r in slow_gen_warnings]}"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_generate_propagates_queue_full_error(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that QueueFullError from semaphore propagates through generate()."""
    mock_config.ollama_request_concurrency = 1
    mock_config.max_queue_depth = 1

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        async def slow_generate(payload: dict[str, Any]) -> dict[str, Any]:
            await asyncio.sleep(10)  # Hold the slot
            return {
                "response": "ok",
                "model": "test",
                "done": True,
                "prompt_eval_count": 10,
                "eval_count": 10,
                "total_duration": 100,
            }

        mock_driver.generate = slow_generate

        # Acquire slot with first request
        task1 = asyncio.create_task(
            gateway.generate("<|turn>user\nPrompt 1<turn|>\n<|turn>model\n")
        )
        await asyncio.sleep(0.05)

        # Queue one request (fills max_queue_depth=1)
        task2 = asyncio.create_task(
            gateway.generate("<|turn>user\nPrompt 2<turn|>\n<|turn>model\n")
        )
        await asyncio.sleep(0.05)

        # Third request should get QueueFullError
        with pytest.raises(QueueFullError):
            await gateway.generate("<|turn>user\nPrompt 3<turn|>\n<|turn>model\n")

        # Cleanup
        task1.cancel()
        task2.cancel()
        with contextlib.suppress(Exception):
            await asyncio.gather(task1, task2, return_exceptions=True)
        await gateway.cleanup()


@pytest.mark.asyncio
async def test_hold_slot_context_manager_acquires_and_releases(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that hold_slot acquires semaphore on enter and releases on exit."""
    mock_config.ollama_request_concurrency = 1
    mock_config.max_queue_depth = 0

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        initial_rt = gateway._semaphore._rt_available

        async with gateway.hold_slot(is_high_priority=True) as (
            wait_time,
            cancel_event,
            task_id,
        ):
            # Slot should be acquired
            assert gateway._semaphore._rt_available < initial_rt
            assert wait_time == 0.0
            # High priority: no cancel_event or task_id
            assert cancel_event is None
            assert task_id is None

        # Slot should be released
        assert gateway._semaphore._rt_available == initial_rt

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_hold_slot_be_provides_cancel_event(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that hold_slot for BE (low priority) provides cancel_event and task_id."""
    mock_config.ollama_request_concurrency = 2
    mock_config.scheduling_rt_reserved_slots = 0  # All BE
    mock_config.max_queue_depth = 0

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        async with gateway.hold_slot(is_high_priority=False) as (
            wait_time,
            cancel_event,
            task_id,
        ):
            assert wait_time == 0.0
            assert cancel_event is not None
            assert task_id is not None
            # Should be registered as active
            assert task_id in gateway._semaphore._active_requests

        # Should be unregistered after exit
        assert len(gateway._semaphore._active_requests) == 0

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_generate_raw_skips_semaphore(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that generate_raw does not acquire semaphore."""
    mock_config.ollama_request_concurrency = 1
    mock_config.max_queue_depth = 0

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        initial_rt = gateway._semaphore._rt_available

        # generate_raw should work without acquiring semaphore
        result = await gateway.generate_raw(
            "<|turn>user\nTest prompt<turn|>\n<|turn>model\n"
        )

        # Semaphore state should be unchanged
        assert gateway._semaphore._rt_available == initial_rt
        assert isinstance(result, LLMGenerateResponse)
        assert result.response == "Test response"

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_generate_filters_runner_startup_params(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """generate() must strip num_ctx/num_batch/num_keep from caller options.

    These are runner startup params fixed by config/Modelfile. Passing a
    caller-supplied value that differs from the base triggers an Ollama
    runner reload (GPU contention / model reload), matching the fix already
    applied to OllamaStreamDriver._merge_options.
    """
    caller_temperature = 0.5
    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        await gateway.generate(
            "<|turn>user\nTest prompt<turn|>\n<|turn>model\n",
            options={
                "num_ctx": 8192,
                "num_batch": 999,
                "num_keep": 5,
                "temperature": caller_temperature,
            },
        )

        sent_payload = mock_driver.generate.call_args.args[0]
        sent_options = sent_payload["options"]
        assert "num_batch" not in sent_options
        assert "num_keep" not in sent_options
        # num_ctx stays at the config/Modelfile base value, not the caller override
        assert sent_options["num_ctx"] == mock_config.llm_num_ctx
        # Sampling params still pass through
        assert sent_options["temperature"] == caller_temperature


@pytest.mark.asyncio
async def test_generate_keeps_pinned_num_gpu(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """generate() must strip a caller-supplied num_gpu.

    The offload split is decided once at runner startup. A caller lowering it
    would reload the runner into a CPU/GPU split, which aborts gemma4 at load,
    so the config base value has to win.
    """
    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        await gateway.generate(
            "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", options={"num_gpu": 0}
        )

        sent_options = mock_driver.generate.call_args.args[0]["options"]
        assert (
            sent_options["num_gpu"]
            == mock_config.get_llm_options.return_value["num_gpu"]
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_generate_raw_filters_runner_startup_params(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """generate_raw() must also strip num_ctx/num_batch/num_keep from options."""
    caller_temperature = 0.5
    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        await gateway.generate_raw(
            "<|turn>user\nTest prompt<turn|>\n<|turn>model\n",
            options={
                "num_ctx": 8192,
                "num_batch": 999,
                "num_keep": 5,
                "temperature": caller_temperature,
            },
        )

        sent_payload = mock_driver.generate.call_args.args[0]
        sent_options = sent_payload["options"]
        assert "num_batch" not in sent_options
        assert "num_keep" not in sent_options
        assert sent_options["num_ctx"] == mock_config.llm_num_ctx
        assert sent_options["temperature"] == caller_temperature

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_preemption_cancels_inflight_generate(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Test that preemption actually cancels an in-flight driver.generate() call.

    Before the fix, cancel_event was only checked before/after generate(),
    not during. This meant a 30-90s Ollama request could not be interrupted.
    After the fix, asyncio.wait(FIRST_COMPLETED) races cancel_event.wait()
    against driver.generate(), and task.cancel() aborts the HTTP connection.
    """
    # Make generate() block until cancelled
    generate_started = asyncio.Event()
    generate_cancelled = asyncio.Event()

    async def slow_generate(payload: dict[str, Any]) -> dict[str, Any]:
        generate_started.set()
        try:
            await asyncio.sleep(60)  # Simulate long LLM inference
        except asyncio.CancelledError:
            generate_cancelled.set()
            raise
        else:
            return {
                "response": "Should not reach here",
                "model": "test-model",
                "done": True,
                "prompt_eval_count": 100,
                "eval_count": 50,
                "total_duration": 1000000,
            }

    mock_driver.generate = slow_generate

    # Add missing config fields for OllamaGateway initialization
    mock_config.scheduling_rt_mode = "lifo"

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        cancel_event = asyncio.Event()
        task_id = "test-preempt-task"

        # Start the cancellable generation in background
        gen_task = asyncio.create_task(
            gateway._generate_with_cancellation(
                {"prompt": "test", "model": "test-model"},
                cancel_event,
                task_id,
            )
        )

        # Wait for generate to actually start
        await generate_started.wait()

        # Simulate preemption: set cancel_event (as HybridPrioritySemaphore does)
        cancel_event.set()

        # The generation should be interrupted with PreemptedException
        with pytest.raises(PreemptedException, match="preempted during generation"):
            await asyncio.wait_for(gen_task, timeout=2.0)

        # Verify the driver.generate() was actually cancelled
        assert generate_cancelled.is_set(), (
            "driver.generate() should have received CancelledError"
        )

        await gateway.cleanup()


@pytest.mark.asyncio
async def test_caller_cancellation_cancels_children_in_generate_with_cancellation(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Caller cancellation during _generate_with_cancellation must cancel and await child tasks."""
    generate_started = asyncio.Event()
    never_finish = asyncio.Event()
    generate_cancelled = False

    async def blocking_generate(payload: dict[str, Any]) -> dict[str, Any]:
        nonlocal generate_cancelled
        generate_started.set()
        try:
            await never_finish.wait()
        except asyncio.CancelledError:
            generate_cancelled = True
            raise
        else:
            return {
                "response": "Should not reach here",
                "model": "test-model",
                "done": True,
            }

    mock_driver.generate = blocking_generate

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        baseline_tasks = set(asyncio.all_tasks())
        outer_task = asyncio.create_task(
            gateway.generate(
                "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", priority="low"
            )
        )

        await generate_started.wait()

        outer_task.cancel()
        with pytest.raises(asyncio.CancelledError):
            await outer_task

        leaked_tasks = {t for t in asyncio.all_tasks() - baseline_tasks if not t.done()}
        try:
            assert generate_cancelled, (
                "driver.generate() should observe CancelledError on caller cancellation"
            )
            assert not leaked_tasks, (
                f"No child tasks should remain pending after caller cancellation, found: {leaked_tasks}"
            )
        finally:
            for t in leaked_tasks:
                t.cancel()
            if leaked_tasks:
                await asyncio.gather(*leaked_tasks, return_exceptions=True)
            await gateway.cleanup()


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("input_prompt", "expected_prompt"),
    [
        (
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
        ),
        (
            "<|turn>user\nHello world<turn|>\n<|turn>model",
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
        ),
        (
            "<|turn>user\nHello world<turn|>\n<|turn>model\n\n  ",
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
        ),
    ],
)
async def test_generate_streaming_prompt_handling(
    mock_config: Mock,
    monkeypatch: pytest.MonkeyPatch,
    input_prompt: str,
    expected_prompt: str,
) -> None:
    """Test that streaming generate payload preserves model-turn newline."""
    captured_payloads = []

    async def mock_stream(payload: dict[str, Any]) -> AsyncIterator[dict[str, Any]]:
        captured_payloads.append(payload)
        yield {"response": "test", "done": True, "model": "test-model"}

    gateway = OllamaGateway(mock_config)
    monkeypatch.setattr(
        gateway.driver, "verify_upstream_kind", AsyncMock(), raising=False
    )
    await gateway.initialize()
    gateway.stream_driver.generate_stream = mock_stream

    result = await gateway.generate(input_prompt, stream=True)
    async for _ in result:
        pass

    assert len(captured_payloads) == 1
    assert captured_payloads[0]["prompt"] == expected_prompt
    await gateway.cleanup()


@pytest.mark.asyncio
@pytest.mark.parametrize(
    ("input_prompt", "expected_prompt"),
    [
        (
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
        ),
        (
            "<|turn>user\nHello world<turn|>\n<|turn>model",
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
        ),
        (
            "<|turn>user\nHello world<turn|>\n<|turn>model\n\n  ",
            "<|turn>user\nHello world<turn|>\n<|turn>model\n",
        ),
    ],
)
async def test_generate_raw_prompt_handling(
    mock_config: Mock,
    monkeypatch: pytest.MonkeyPatch,
    input_prompt: str,
    expected_prompt: str,
) -> None:
    """Test that generate_raw payload preserves model-turn newline."""
    captured_payloads = []

    async def mock_generate(
        payload: dict[str, Any], *args: object, **kwargs: object
    ) -> dict[str, Any]:
        captured_payloads.append(payload)
        return {"response": "test", "done": True, "model": "test-model"}

    gateway = OllamaGateway(mock_config)
    monkeypatch.setattr(
        gateway.driver, "verify_upstream_kind", AsyncMock(), raising=False
    )
    await gateway.initialize()
    gateway.driver.generate = mock_generate

    await gateway.generate_raw(input_prompt)

    assert len(captured_payloads) == 1
    assert captured_payloads[0]["prompt"] == expected_prompt
    await gateway.cleanup()


@pytest.mark.asyncio
async def test_streaming_aclose_closes_inner_driver_stream_without_gc(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Closing the outer streaming generator must deterministically close the inner driver generator."""
    inner_closed = False

    async def mock_generate_stream(
        payload: dict[str, Any],
    ) -> AsyncIterator[dict[str, Any]]:
        nonlocal inner_closed
        try:
            yield {"response": "chunk0", "model": "test-model", "done": False}
            yield {"response": "chunk1", "model": "test-model", "done": True}
        finally:
            inner_closed = True

    mock_stream_driver = AsyncMock()
    mock_stream_driver.generate_stream = mock_generate_stream
    mock_stream_driver.initialize = AsyncMock()
    mock_stream_driver.cleanup = AsyncMock()

    with (
        patch(
            "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
        ),
        patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ),
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()

        gc_was_enabled = gc.isenabled()
        gc.disable()
        try:
            result = await gateway.generate(
                "<|turn>user\nTest prompt<turn|>\n<|turn>model\n", stream=True
            )
            assert not isinstance(result, LLMGenerateResponse)
            first = await anext(result)
            assert first.response == "chunk0"
            assert not inner_closed
            await result.aclose()
            assert inner_closed, (
                "Inner stream_driver.generate_stream generator must be closed immediately on outer aclose()"
            )
        finally:
            if gc_was_enabled:
                gc.enable()


@pytest.mark.asyncio
async def test_generate_raw_retries_on_oom_exception_and_reraises_non_oom(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """generate_raw catches OOM exceptions, switches to 2-model mode, retries once with the routed model, and re-raises non-OOM errors."""
    mock_config.oom_detection_enabled = True
    mock_config.model_routing_enabled = True

    with patch(
        "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()
        try:
            gateway.model_router.select_model = Mock(
                side_effect=[("gemma4-e4b-60k", 61440), ("gemma4-e4b-12k", 8192)]
            )
            driver_responses: list[object] = [
                RuntimeError("Ollama API error: HTTP 500 - CUDA out of memory"),
                {
                    "response": "ok",
                    "model": "gemma4-e4b-12k",
                    "done": True,
                },
            ]
            mock_driver.generate = AsyncMock(side_effect=driver_responses)

            result = await gateway.generate_raw(
                "<|turn>user\nTest prompt<turn|>\n<|turn>model\n"
            )

            assert result.response == "ok"
            assert result.model == "gemma4-e4b-12k"
            assert gateway.oom_detector.two_model_mode is True
            assert mock_driver.generate.call_count == len(driver_responses)

            gateway.model_router.select_model = Mock(
                return_value=("gemma4-e4b-12k", 8192)
            )
            mock_driver.generate = AsyncMock(
                side_effect=RuntimeError("Ollama API error: HTTP 500 - internal error")
            )
            with pytest.raises(RuntimeError, match="internal error"):
                await gateway.generate_raw(
                    "<|turn>user\nTest prompt<turn|>\n<|turn>model\n"
                )
        finally:
            await gateway.cleanup()


def _instrument_semaphore_release(
    gateway: OllamaGateway,
    events: list[str],
    released_priorities: list[bool],
) -> None:
    """Wrap gateway._semaphore.release to record release ordering and priority."""
    orig_release = gateway._semaphore.release

    def tracked_release(
        slot_id: int | None = None,
        was_high_priority: bool = False,
    ) -> None:
        events.append("slot_released")
        released_priorities.append(was_high_priority)
        orig_release(slot_id=slot_id, was_high_priority=was_high_priority)

    gateway._semaphore.release = tracked_release  # type: ignore[method-assign]


@pytest.mark.asyncio
async def test_chat_stream_break_with_aclosing_closes_driver_before_releasing_slot(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Breaking out of aclosing(chat_stream) must close upstream driver before releasing RT slot."""
    events: list[str] = []
    released_priorities: list[bool] = []
    first_chunk = {"message": {"content": "a"}, "done": False}
    second_chunk = {"message": {"content": "b"}, "done": True}

    async def fake_chat_stream(
        _payload: dict[str, Any],
    ) -> AsyncGenerator[dict[str, Any]]:
        try:
            yield first_chunk
            yield second_chunk
        finally:
            events.append("driver_closed")

    mock_stream_driver = AsyncMock()
    mock_stream_driver.chat_stream = fake_chat_stream
    mock_stream_driver.initialize = AsyncMock()
    mock_stream_driver.cleanup = AsyncMock()

    with (
        patch(
            "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
        ),
        patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ),
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()
        _instrument_semaphore_release(gateway, events, released_priorities)
        initial_rt = gateway._semaphore._rt_available

        gc_was_enabled = gc.isenabled()
        gc.disable()
        try:
            gen = await gateway.chat_stream(
                {"messages": [{"role": "user", "content": "hi"}]}
            )
            assert gateway._semaphore._rt_available < initial_rt

            received: list[dict[str, Any]] = []
            async with contextlib.aclosing(gen) as stream:
                async for chunk in stream:
                    received.append(chunk)
                    break

            assert received == [first_chunk]
            assert events == ["driver_closed", "slot_released"]
            assert released_priorities == [True]
            assert gateway._semaphore._rt_available == initial_rt
        finally:
            if gc_was_enabled:
                gc.enable()
            await gateway.cleanup()


@pytest.mark.asyncio
async def test_chat_stream_explicit_aclose_closes_driver_before_releasing_slot(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Explicit gen.aclose() must close upstream driver before releasing RT slot."""
    events: list[str] = []
    released_priorities: list[bool] = []
    first_chunk = {"message": {"content": "a"}, "done": False}
    second_chunk = {"message": {"content": "b"}, "done": True}

    async def fake_chat_stream(
        _payload: dict[str, Any],
    ) -> AsyncGenerator[dict[str, Any]]:
        try:
            yield first_chunk
            yield second_chunk
        finally:
            events.append("driver_closed")

    mock_stream_driver = AsyncMock()
    mock_stream_driver.chat_stream = fake_chat_stream
    mock_stream_driver.initialize = AsyncMock()
    mock_stream_driver.cleanup = AsyncMock()

    with (
        patch(
            "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
        ),
        patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ),
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()
        _instrument_semaphore_release(gateway, events, released_priorities)
        initial_rt = gateway._semaphore._rt_available

        gc_was_enabled = gc.isenabled()
        gc.disable()
        try:
            gen = await gateway.chat_stream(
                {"messages": [{"role": "user", "content": "hi"}]}
            )
            assert gateway._semaphore._rt_available < initial_rt

            first = await anext(gen)
            assert first == first_chunk
            assert events == []

            await gen.aclose()

            assert events == ["driver_closed", "slot_released"]
            assert released_priorities == [True]
            assert gateway._semaphore._rt_available == initial_rt
        finally:
            if gc_was_enabled:
                gc.enable()
            await gateway.cleanup()


@pytest.mark.asyncio
async def test_chat_stream_upstream_exception_closes_driver_before_releasing_slot(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """Upstream mid-stream errors must close driver before releasing RT slot and re-raise."""
    caplog.set_level(logging.ERROR)
    events: list[str] = []
    released_priorities: list[bool] = []
    first_chunk = {"message": {"content": "partial"}, "done": False}

    async def failing_chat_stream(
        _payload: dict[str, Any],
    ) -> AsyncGenerator[dict[str, Any]]:
        try:
            yield first_chunk
            msg = "upstream chat boom"
            raise RuntimeError(msg)
        finally:
            events.append("driver_closed")

    mock_stream_driver = AsyncMock()
    mock_stream_driver.chat_stream = failing_chat_stream
    mock_stream_driver.initialize = AsyncMock()
    mock_stream_driver.cleanup = AsyncMock()

    with (
        patch(
            "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
        ),
        patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ),
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()
        _instrument_semaphore_release(gateway, events, released_priorities)
        initial_rt = gateway._semaphore._rt_available
        try:
            gen = await gateway.chat_stream(
                {"messages": [{"role": "user", "content": "hi"}]}
            )
            assert gateway._semaphore._rt_available < initial_rt

            first = await anext(gen)
            assert first == first_chunk
            assert events == []

            with pytest.raises(RuntimeError, match="upstream chat boom"):
                await anext(gen)

            assert events == ["driver_closed", "slot_released"]
            assert released_priorities == [True]
            assert gateway._semaphore._rt_available == initial_rt
            assert any("Chat stream error" in rec.message for rec in caplog.records)
        finally:
            await gateway.cleanup()


@pytest.mark.asyncio
async def test_chat_stream_thrown_exception_closes_driver_before_releasing_slot(
    mock_config: Mock, mock_driver: AsyncMock, caplog: pytest.LogCaptureFixture
) -> None:
    """An exception thrown into chat_stream mid-stream must close driver before releasing RT slot."""
    caplog.set_level(logging.ERROR)
    events: list[str] = []
    released_priorities: list[bool] = []
    first_chunk = {"message": {"content": "partial"}, "done": False}
    second_chunk = {"message": {"content": "rest"}, "done": True}

    async def fake_chat_stream(
        _payload: dict[str, Any],
    ) -> AsyncGenerator[dict[str, Any]]:
        try:
            yield first_chunk
            yield second_chunk
        finally:
            events.append("driver_closed")

    mock_stream_driver = AsyncMock()
    mock_stream_driver.chat_stream = fake_chat_stream
    mock_stream_driver.initialize = AsyncMock()
    mock_stream_driver.cleanup = AsyncMock()

    with (
        patch(
            "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
        ),
        patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ),
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()
        _instrument_semaphore_release(gateway, events, released_priorities)
        initial_rt = gateway._semaphore._rt_available

        gc_was_enabled = gc.isenabled()
        gc.disable()
        try:
            gen = await gateway.chat_stream(
                {"messages": [{"role": "user", "content": "hi"}]}
            )
            assert await anext(gen) == first_chunk
            assert events == []

            with pytest.raises(RuntimeError, match="downstream chat boom"):
                await gen.athrow(RuntimeError("downstream chat boom"))

            assert events == ["driver_closed", "slot_released"]
            assert released_priorities == [True]
            assert gateway._semaphore._rt_available == initial_rt
            assert any("Chat stream error" in rec.message for rec in caplog.records)
        finally:
            if gc_was_enabled:
                gc.enable()
            await gateway.cleanup()


@pytest.mark.asyncio
async def test_chat_stream_normal_completion_yields_all_chunks_and_releases_slot(
    mock_config: Mock, mock_driver: AsyncMock
) -> None:
    """Normal chat_stream completion yields all chunks, closes driver, and releases RT slot."""
    events: list[str] = []
    released_priorities: list[bool] = []
    expected_chunks = [
        {"message": {"content": "hello"}, "done": False},
        {"message": {"content": " world"}, "done": True},
    ]

    async def fake_chat_stream(
        _payload: dict[str, Any],
    ) -> AsyncGenerator[dict[str, Any]]:
        try:
            for item in expected_chunks:
                yield item
        finally:
            events.append("driver_closed")

    mock_stream_driver = AsyncMock()
    mock_stream_driver.chat_stream = fake_chat_stream
    mock_stream_driver.initialize = AsyncMock()
    mock_stream_driver.cleanup = AsyncMock()

    with (
        patch(
            "news_creator.gateway.ollama_gateway.OllamaDriver", return_value=mock_driver
        ),
        patch(
            "news_creator.gateway.ollama_gateway.OllamaStreamDriver",
            return_value=mock_stream_driver,
        ),
    ):
        gateway = OllamaGateway(mock_config)
        await gateway.initialize()
        _instrument_semaphore_release(gateway, events, released_priorities)
        initial_rt = gateway._semaphore._rt_available
        try:
            gen = await gateway.chat_stream(
                {"messages": [{"role": "user", "content": "hi"}]}
            )
            assert gateway._semaphore._rt_available < initial_rt

            received = [chunk async for chunk in gen]

            assert received == expected_chunks
            assert events == ["driver_closed", "slot_released"]
            assert released_priorities == [True]
            assert gateway._semaphore._rt_available == initial_rt
        finally:
            await gateway.cleanup()
