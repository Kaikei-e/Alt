// ABOUTME: Domain-level sentinel errors for the pre-processor service
// ABOUTME: These errors are used with errors.Is() for error type checking
package domain

import "errors"

// Article-related errors
var (
	// ErrArticleNotFound indicates the requested article does not exist
	ErrArticleNotFound = errors.New("article not found")

	// ErrArticleContentEmpty indicates the article exists but has no content
	ErrArticleContentEmpty = errors.New("article content is empty")

	// ErrContentTooShort indicates content is below minimum length for summarization
	ErrContentTooShort = errors.New("content too short for summarization")

	// ErrContentTooLong indicates content exceeds maximum length for summarization
	// Large content (>100KB) causes timeouts on 8GB VRAM GPUs
	ErrContentTooLong = errors.New("content too long for summarization")

	// ErrContentNotProcessable indicates the content cannot be summarized by the model
	// (e.g., model degeneration producing empty/whitespace output). Retried through
	// the bounded retry path and dead-lettered once retries are exhausted.
	ErrContentNotProcessable = errors.New("content not processable by model")
)

// Job-related errors
var (
	// ErrJobNotFound indicates the requested job does not exist
	ErrJobNotFound = errors.New("job not found")

	ErrInvalidSummarizeOrigin = errors.New("summarize origin must be user or system")

	// ErrLeaseLost indicates the caller's lease on a queue row expired and the
	// row now belongs to another worker, or has already been closed by one.
	ErrLeaseLost = errors.New("lease lost to another worker")
)

// Validation errors
var (
	// ErrInvalidRequest indicates the request format is invalid
	ErrInvalidRequest = errors.New("invalid request format")

	// ErrMissingArticleID indicates article_id field is required but missing
	ErrMissingArticleID = errors.New("article ID is required")
)

// External service errors
var (
	// ErrNewsCreatorUnavailable indicates news-creator service is not reachable
	ErrNewsCreatorUnavailable = errors.New("news-creator service unavailable")

	// ErrServiceOverloaded indicates downstream service returned 429 (queue full)
	ErrServiceOverloaded = errors.New("downstream service overloaded")

	// ErrUpstreamBusy indicates the downstream summarization pipeline is likely
	// still processing an earlier request for the same article (502/503/504 or
	// client-side header/context timeout). Treated as retryable with backoff,
	// and signals the worker to re-check whether the original request
	// succeeded before moving the job to dead_letter.
	ErrUpstreamBusy = errors.New("upstream summarization pipeline busy")
)
