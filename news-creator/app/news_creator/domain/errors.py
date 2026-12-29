"""Domain errors and exceptions for News Creator Service."""


class PreemptedException(Exception):  # noqa: N818 - public exception name kept for compatibility
    """Raised when a BE request is preempted for RT priority."""

    pass


class QueueFullError(Exception):
    """Raised when the queue depth limit is exceeded."""

    pass


class SummaryRefusedError(RuntimeError):
    """Raised when the model declined to summarize instead of summarizing."""

    pass


class CardGenerationInvariantError(RuntimeError):
    """Raised when an internal invariant in card generation is violated."""

    pass


class UntemplatedRawPromptError(ValueError):
    """Raised when a raw Ollama prompt lacks required Gemma 4 turn tokens."""

    pass
