// Package constants provides shared constants used across the alt-backend codebase.
// This package centralizes magic numbers and configuration values for better maintainability.
package constants

import "time"

// Timeout constants for HTTP requests and network operations.
const (
	// DefaultRequestTimeout is the default timeout for HTTP requests.
	DefaultRequestTimeout = 60 * time.Second

	// DefaultFeedFetchTimeout is the timeout for RSS feed fetching operations.
	DefaultFeedFetchTimeout = 60 * time.Second
)
