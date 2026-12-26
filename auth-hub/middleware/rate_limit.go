package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v5"
	"golang.org/x/time/rate"
)

// RateLimitConfig defines per-endpoint rate limit settings.
type RateLimitConfig struct {
	// Rate is the number of requests allowed per second.
	Rate rate.Limit
	// Burst is the maximum burst size.
	Burst int
}

// ipLimiter holds a rate limiter and the last time it was seen.
type ipLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// RateLimiter provides IP-based rate limiting per endpoint group.
type RateLimiter struct {
	mu       sync.Mutex
	limiters map[string]*ipLimiter
	rate     rate.Limit
	burst    int
}

// NewRateLimiter creates a new per-IP rate limiter.
func NewRateLimiter(r rate.Limit, burst int) *RateLimiter {
	rl := &RateLimiter{
		limiters: make(map[string]*ipLimiter),
		rate:     r,
		burst:    burst,
	}
	go rl.cleanupLoop()
	return rl
}

const maxTrackedIPs = 10000

// getLimiter returns the rate limiter for the given IP, creating one if needed.
func (rl *RateLimiter) getLimiter(ip string) *rate.Limiter {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if l, exists := rl.limiters[ip]; exists {
		l.lastSeen = time.Now()
		return l.limiter
	}

	// Evict stale entries or oldest entry if map reaches capacity to prevent memory exhaustion.
	if len(rl.limiters) >= maxTrackedIPs {
		var oldestIP string
		var oldestTime time.Time
		now := time.Now()
		for k, v := range rl.limiters {
			if now.Sub(v.lastSeen) > 5*time.Minute {
				delete(rl.limiters, k)
				continue
			}
			if oldestIP == "" || v.lastSeen.Before(oldestTime) {
				oldestIP = k
				oldestTime = v.lastSeen
			}
		}
		if len(rl.limiters) >= maxTrackedIPs && oldestIP != "" {
			delete(rl.limiters, oldestIP)
		}
	}

	limiter := rate.NewLimiter(rl.rate, rl.burst)
	rl.limiters[ip] = &ipLimiter{limiter: limiter, lastSeen: time.Now()}
	return limiter
}

// knownLimiter returns the limiter for key, or nil if there is none.
func (rl *RateLimiter) knownLimiter(key string) *rate.Limiter {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	l, exists := rl.limiters[key]
	if !exists {
		return nil
	}
	l.lastSeen = time.Now()
	return l.limiter
}

func (rl *RateLimiter) forget(key string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	delete(rl.limiters, key)
}

// cleanupLoop removes stale entries every 3 minutes.
func (rl *RateLimiter) cleanupLoop() {
	ticker := time.NewTicker(3 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		rl.mu.Lock()
		for ip, l := range rl.limiters {
			if time.Since(l.lastSeen) > 5*time.Minute {
				delete(rl.limiters, ip)
			}
		}
		rl.mu.Unlock()
	}
}

func containsAddr(cidrs []netip.Prefix, addr netip.Addr) bool {
	for _, p := range cidrs {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// NewTrustedProxyIPExtractor extracts the client IP from X-Forwarded-For only
// when the immediate socket peer is inside cidrs, returning the right-most
// entry outside cidrs and falling back to the socket peer address otherwise.
func NewTrustedProxyIPExtractor(cidrs []netip.Prefix) echo.IPExtractor {
	copied := make([]netip.Prefix, len(cidrs))
	copy(copied, cidrs)

	return func(req *http.Request) string {
		host, _, err := net.SplitHostPort(req.RemoteAddr)
		if err != nil {
			host = strings.TrimSpace(req.RemoteAddr)
		}
		peerAddr, err := netip.ParseAddr(host)
		if err != nil {
			return host
		}
		peerAddr = peerAddr.Unmap()
		peerStr := peerAddr.String()

		if len(copied) == 0 || !containsAddr(copied, peerAddr) {
			return peerStr
		}

		xffValues := req.Header.Values(echo.HeaderXForwardedFor)
		if len(xffValues) == 0 {
			return peerStr
		}

		var entries []string
		for _, line := range xffValues {
			entries = append(entries, strings.Split(line, ",")...)
		}

		for i := len(entries) - 1; i >= 0; i-- {
			candidate, err := netip.ParseAddr(strings.TrimSpace(entries[i]))
			if err != nil {
				return peerStr
			}
			candidate = candidate.Unmap()
			if !containsAddr(copied, candidate) {
				return candidate.String()
			}
		}

		return peerStr
	}
}

var directIPExtractor = NewTrustedProxyIPExtractor(nil)

func callerAddress(c *echo.Context) string {
	if c.Echo() != nil && c.Echo().IPExtractor != nil {
		return c.RealIP()
	}
	return directIPExtractor(c.Request())
}

func tooManyRequests(c *echo.Context, r rate.Limit) error {
	retryAfter := max(int(1.0/float64(r)), 1)
	c.Response().Header().Set("Retry-After", strconv.Itoa(retryAfter))
	return echo.NewHTTPError(http.StatusTooManyRequests, "rate limit exceeded")
}

// Middleware returns an Echo middleware that enforces the rate limit.
func (rl *RateLimiter) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if !rl.getLimiter(callerAddress(c)).Allow() {
				return tooManyRequests(c, rl.rate)
			}

			return next(c)
		}
	}
}
