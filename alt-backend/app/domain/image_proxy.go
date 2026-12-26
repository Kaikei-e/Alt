package domain

import (
	"errors"
	"time"
)

// ImageProxyResult represents a processed image ready for serving.
type ImageProxyResult struct {
	Data        []byte
	ContentType string
	Width       int
	Height      int
	SizeBytes   int
	ETag        string
	ExpiresAt   time.Time
}

// ImageProxyCacheEntry represents a cached image in the database.
type ImageProxyCacheEntry struct {
	URLHash     string
	OriginalURL string
	Data        []byte
	ContentType string
	Width       int
	Height      int
	SizeBytes   int
	ETag        string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

const (
	// ImageProxyCacheTTL is the default TTL for cached images.
	ImageProxyCacheTTL = 7 * 24 * time.Hour

	// ImageProxyMaxWidth is the maximum width for resized images.
	ImageProxyMaxWidth = 600

	// ImageProxyWebPQuality is the WebP encoding quality (0-100).
	ImageProxyWebPQuality = 80

	// ImageProxyMaxSize is the maximum size of compressed image data (1MB).
	ImageProxyMaxSize = 1 * 1024 * 1024
)

// ErrImageUnusable marks an answer that will not change by asking again soon; any other fetch error may pass.
var ErrImageUnusable = errors.New("image unusable")

// ImageWarmOutcome is what one attempt to fetch an image ahead of its reader left behind.
type ImageWarmOutcome string

const (
	// ImageWarmed means the bytes are in the cache.
	ImageWarmed ImageWarmOutcome = "warmed"
	// ImageWarmPermanentFailure means the origin's answer cannot become a cached image.
	ImageWarmPermanentFailure ImageWarmOutcome = "permanent_failure"
	// ImageWarmTransientFailure means the origin could not be reached or could not answer now.
	ImageWarmTransientFailure ImageWarmOutcome = "transient_failure"
	// ImageWarmBlockedDomain means our allow-list refused the host. The origin was not asked.
	ImageWarmBlockedDomain ImageWarmOutcome = "blocked_domain"
	// ImageWarmInternalFailure means the fault is ours and says nothing about the image.
	ImageWarmInternalFailure ImageWarmOutcome = "internal_failure"
)

// RetryAfter is how long to leave the origin alone; zero sets no bar.
func (o ImageWarmOutcome) RetryAfter() time.Duration {
	switch o {
	case ImageWarmPermanentFailure:
		// Still asked daily: a decoder or URL rule of ours may be what refused it.
		return 24 * time.Hour
	case ImageWarmTransientFailure:
		// Long enough that a dead host does not fill every hourly run with timeouts.
		return 6 * time.Hour
	default:
		return 0
	}
}
