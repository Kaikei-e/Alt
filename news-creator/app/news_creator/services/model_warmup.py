"""Model warmup service for preloading models with keep_alive."""

import asyncio
import logging

from news_creator.config.config import NewsCreatorConfig
from news_creator.driver.llamacpp_driver import LlamaCppDriver
from news_creator.driver.ollama_driver import OllamaDriver

logger = logging.getLogger(__name__)


class ModelWarmupService:
    """Service for warming up Ollama models with keep_alive."""

    def __init__(
        self,
        config: NewsCreatorConfig,
        driver: OllamaDriver | LlamaCppDriver,
    ) -> None:
        """
        Initialize model warmup service.

        Args:
            config: News Creator configuration
            driver: Ollama driver instance
        """
        self.config = config
        self.driver = driver

    async def warmup_models(self) -> None:
        """
        Warm up models based on configuration.

        - 2-model mode: Warm up the primary bucket model only (60K is loaded on-demand)
        - Single model mode: Warm up default model
        """
        if self.config.llm_backend == "llamacpp":
            # llama-server preloads the GGUF model at process startup; keep_alive warmup is a no-op.
            logger.info(
                "Model warmup disabled for llm_backend=llamacpp",
                extra={"llm_backend": self.config.llm_backend},
            )
            return

        if not self.config.warmup_enabled:
            logger.info("Model warmup is disabled")
            return

        # Use longer keep_alive to ensure the primary bucket model stays in GPU memory
        # Default is 30 minutes, but we use 24h to match entrypoint.sh
        keep_alive_minutes = max(
            self.config.warmup_keep_alive_minutes, 1440
        )  # At least 24h
        keep_alive_str = f"{keep_alive_minutes}m"

        try:
            models_to_warmup = []
            if self.config.model_routing_enabled:
                # RTX 4060最適化: primary bucket のみをウォームアップ（60Kはオンデマンドでロード）
                models_to_warmup = [
                    self.config.model_8k_name,
                ]
                logger.info(
                    "Warming up primary bucket model only (60K will be loaded on-demand when needed)"
                )
            else:
                # Single model mode: warm up default model
                models_to_warmup = [self.config.model_name]

            if len(models_to_warmup) > 0:
                logger.info(
                    "Warming up %s model(s): %s (keep_alive: %s)",
                    len(models_to_warmup),
                    ", ".join(models_to_warmup),
                    keep_alive_str,
                )

            # Warm up models in parallel
            warmup_tasks = [
                self._warmup_single_model(model, keep_alive_str)
                for model in models_to_warmup
            ]
            # Partial-failure allowed: individual model warmup failures are logged
            # and must not abort warming remaining models.
            results = await asyncio.gather(*warmup_tasks, return_exceptions=True)

            # Log results (errors only)
            for model, result in zip(models_to_warmup, results, strict=True):
                if isinstance(result, Exception):
                    logger.warning(
                        "Failed to warm up model %s: %s",
                        model,
                        result,
                        exc_info=result,
                    )

        except Exception:
            logger.exception(
                "Error during model warmup. Continuing without warmup.",
            )

    async def _warmup_single_model(self, model_name: str, keep_alive: str) -> None:
        """
        Warm up a single model.

        Args:
            model_name: Name of the model to warm up
            keep_alive: Keep-alive duration string (e.g., "30m")
        """
        try:
            # Include runner startup parameters (num_ctx, num_batch, num_gpu,
            # num_keep) from config so warmup does not start a runner with
            # Ollama defaults that immediately reloads on the first real call.
            base_options = self.config.get_llm_options()
            warmup_options = {
                k: base_options[k]
                for k in ("num_ctx", "num_batch", "num_gpu", "num_keep")
                if k in base_options
            }
            warmup_options["num_predict"] = 1

            # Use a simple ping message to warm up the model
            payload = {
                "model": model_name,
                "prompt": "ping",
                "stream": False,
                "keep_alive": keep_alive,
                "options": warmup_options,
            }

            logger.debug("Warming up model %s...", model_name)
            response = await self.driver.generate(payload)

            if "response" in response:
                logger.debug(
                    "Model %s warmed up (keep_alive: %s)", model_name, keep_alive
                )
            else:
                logger.warning(
                    "Model %s warmup response missing 'response' field",
                    model_name,
                    extra={"response_keys": list(response.keys())},
                )

        except Exception:
            logger.exception(
                "Failed to warm up model %s",
                model_name,
            )
            raise
