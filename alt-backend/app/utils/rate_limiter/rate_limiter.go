// Package rate_limiter provides host-based rate limiting for external API calls.
// It ensures compliance with rate limits by throttling requests to each unique host.
package rate_limiter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	hostLimiterIdleTTL = time.Hour
	maxIdleHostSweep   = 1024
)

// HostRateLimiter implements per-host rate limiting using token bucket algorithm.
// It maintains separate rate limiters for each unique host to prevent exceeding
// external API rate limits.
//
// The token bucket is per process. When a Coordination is supplied (see
// distributed.go), a shared slot store arbitrates the same interval across
// every process that fetches from the open internet — which is what keeps
// CLAUDE.md rule 2 a promise about the host rather than about one binary.
type HostRateLimiter struct {
	limiters map[string]*rate.Limiter
	// currentIntervals tracks each host's post-backoff interval so repeated
	// 429s double from the host's own current interval (true exponential
	// backoff) instead of always doubling the configured base interval.
	// A host absent from this map is still at the base interval.
	currentIntervals map[string]time.Duration
	lastSeen         map[string]time.Time
	turns            map[string]hostTurn
	mu               sync.RWMutex
	interval         time.Duration
	burst            int
	now              func() time.Time

	// coord is the cross-process arbiter. Zero value = ModeLocal.
	coord Coordination
	// degraded state for the rate-limited "coordination is down" warning.
	degraded        bool
	degradedCount   int
	lastDegradedLog time.Time
	// logger is nil outside tests; log() falls back to slog.Default().
	logger *slog.Logger
}

// NewHostRateLimiter creates a new HostRateLimiter with the specified interval
// between requests to the same host. The interval should be at least 5 seconds
// for external API compliance. An optional burst parameter controls how many
// requests can be made immediately before rate limiting kicks in (default: 1).
func NewHostRateLimiter(interval time.Duration, burst ...int) *HostRateLimiter {
	b := 1
	if len(burst) > 0 && burst[0] > 0 {
		b = burst[0]
	}
	return &HostRateLimiter{
		limiters:         make(map[string]*rate.Limiter),
		currentIntervals: make(map[string]time.Duration),
		lastSeen:         make(map[string]time.Time),
		turns:            make(map[string]hostTurn),
		interval:         interval,
		burst:            b,
		now:              time.Now,
	}
}

// WaitForHost blocks until the rate limiter allows a request to the host
// extracted from the URL. It returns an error if the URL is invalid or
// if the context is cancelled.
//
// Two gates, in this order:
//
//  1. the in-process token bucket, which serialises this process's own
//     goroutines and therefore keeps step 2 to one round trip per interval
//     rather than one per caller;
//  2. the shared slot, when coordination is configured.
//
// Step 2 degrades (with a loud warning) to one request per interval in this
// process if the arbiter is unreachable. Step 1 alone would let a burst through.
func (h *HostRateLimiter) WaitForHost(ctx context.Context, urlStr string) error {
	parsedURL, err := url.Parse(urlStr)
	if err != nil {
		return err
	}

	host := parsedURL.Host
	if host == "" {
		return &url.Error{Op: "parse", URL: urlStr, Err: errors.New("missing host in URL")}
	}

	limiter := h.getLimiterForHost(host)

	if err := limiter.Wait(ctx); err != nil {
		return fmt.Errorf("wait for host %q: %w", host, err)
	}

	return h.waitForSlot(ctx, host)
}

func (h *HostRateLimiter) getLimiterForHost(host string) *rate.Limiter {
	now := h.currentTime()
	h.mu.Lock()
	defer h.mu.Unlock()

	if limiter, exists := h.limiters[host]; exists {
		h.lastSeen[host] = now
		return limiter
	}

	h.evictIdleLocked(now)
	limiter := rate.NewLimiter(rate.Every(h.interval), h.burst)
	h.limiters[host] = limiter
	h.lastSeen[host] = now
	return limiter
}

func (h *HostRateLimiter) setClock(now func() time.Time) {
	h.mu.Lock()
	h.now = now
	h.mu.Unlock()
}

func (h *HostRateLimiter) currentTime() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *HostRateLimiter) evictIdleLocked(now time.Time) {
	idleTTL := hostLimiterIdleTTL
	if minTTL := h.interval * 2; minTTL > idleTTL {
		idleTTL = minTTL
	}
	swept := 0
	for host := range h.limiters {
		if swept >= maxIdleHostSweep {
			break
		}
		swept++
		if _, backedOff := h.currentIntervals[host]; backedOff {
			continue
		}
		if last, ok := h.lastSeen[host]; ok && now.Sub(last) > idleTTL {
			delete(h.limiters, host)
			delete(h.lastSeen, host)
			delete(h.turns, host)
		}
	}
}

// RetryAfterFor reports how long a caller that just failed to get its turn
// should wait before asking again: the host's current interval, which is the
// base one unless a 429 widened it. Unlike a publisher that went quiet, a host
// slot knows roughly when it frees, and that timing is worth handing to the
// client instead of discarding.
func (h *HostRateLimiter) RetryAfterFor(urlStr string) time.Duration {
	parsedURL, err := url.Parse(urlStr)
	if err != nil || parsedURL.Host == "" {
		return h.interval
	}
	return h.slotTTL(parsedURL.Host)
}

// RecordRateLimitHit increases backoff for a host after a 429 response.
// It respects the Retry-After duration if provided, otherwise doubles the
// host's current interval (the base interval on the first hit, then whatever
// the previous backoff left it at). The backoff is capped at 1 hour maximum.
// Call RecordSuccess once the host responds normally again to decay the
// backoff back to the base interval.
func (h *HostRateLimiter) RecordRateLimitHit(host string, retryAfter time.Duration) {
	now := h.currentTime()
	h.mu.Lock()
	defer h.mu.Unlock()

	// Use Retry-After header if provided, otherwise double the host's
	// current interval (falls back to the base interval if not yet backed off).
	backoff := retryAfter
	if backoff == 0 {
		current, backedOff := h.currentIntervals[host]
		if !backedOff {
			current = h.interval
		}
		backoff = current * 2
	}

	// Cap at 1 hour max
	if backoff > time.Hour {
		backoff = time.Hour
	}

	h.currentIntervals[host] = backoff
	// Widen the interval on the EXISTING limiter instead of swapping in a new
	// one. A freshly constructed rate.Limiter starts with a full token bucket, so
	// recreating it here refilled the bucket to `burst` on every 429 — handing
	// back a full burst of immediate requests and skipping past the backoff we
	// just computed. SetLimit preserves the current token deficit (whatever the
	// process already consumed), so the next request actually waits the new
	// interval. A host not seen yet has no throttle to preserve, so it gets a
	// fresh limiter whose burst is intentionally available.
	if lim, exists := h.limiters[host]; exists {
		lim.SetLimit(rate.Every(backoff))
	} else {
		h.evictIdleLocked(now)
		h.limiters[host] = rate.NewLimiter(rate.Every(backoff), h.burst)
	}
	h.lastSeen[host] = now
}

// RecordSuccess decays a host's rate limiter back to the configured base
// interval. Call this after a successful (non-429) response so a host that
// was previously backed off recovers instead of staying throttled forever.
// It is a no-op if the host was never backed off.
func (h *HostRateLimiter) RecordSuccess(host string) {
	now := h.currentTime()
	h.mu.Lock()
	defer h.mu.Unlock()

	if _, backedOff := h.currentIntervals[host]; !backedOff {
		return
	}

	delete(h.currentIntervals, host)
	// A new limiter would hand back a full burst; see RecordRateLimitHit.
	h.limiters[host].SetLimit(rate.Every(h.interval))
	h.lastSeen[host] = now
}
