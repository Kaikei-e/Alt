// Package handler provides HTTP handlers for the BFF service.
package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// DedupResult holds the result of a deduplicated request.
type DedupResult struct {
	Body       []byte
	StatusCode int
	Headers    http.Header
}

// Clone creates a deep copy of the result.
func (r *DedupResult) Clone() *DedupResult {
	if r == nil {
		return nil
	}

	bodyCopy := make([]byte, len(r.Body))
	copy(bodyCopy, r.Body)

	headersCopy := make(http.Header)
	for k, v := range r.Headers {
		headersCopy[k] = append([]string{}, v...)
	}

	return &DedupResult{
		Body:       bodyCopy,
		StatusCode: r.StatusCode,
		Headers:    headersCopy,
	}
}

// RequestDeduplicator deduplicates identical concurrent requests.
//
// Broadcasting the single in-flight result to every waiter is delegated to
// singleflight.Group, which has no cap on the number of waiters (unlike the
// previous hand-rolled buffered-channel fan-out, which silently dropped the
// result for the 11th+ concurrent waiter).
type RequestDeduplicator struct {
	mu       sync.Mutex
	group    singleflight.Group
	pending  map[string]struct{}
	window   time.Duration
	lastUsed map[string]time.Time
}

// NewRequestDeduplicator creates a new deduplicator with the given window.
// Requests within the window will be deduplicated.
func NewRequestDeduplicator(window time.Duration) *RequestDeduplicator {
	d := &RequestDeduplicator{
		pending:  make(map[string]struct{}),
		lastUsed: make(map[string]time.Time),
		window:   window,
	}
	go d.cleanupLoop()
	return d
}

// cleanupLoop periodically evicts stale lastUsed entries so the map doesn't
// grow unboundedly over the process lifetime (mirrors auth-hub's
// middleware.RateLimiter.cleanupLoop).
func (d *RequestDeduplicator) cleanupLoop() {
	ticker := time.NewTicker(3 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		d.Cleanup()
	}
}

// Do executes the function, deduplicating concurrent requests with the same key.
// If another request with the same key is in progress, the caller waits for
// that request to complete and receives the same result via singleflight.
// A caller whose ctx ends stops waiting; fn runs on for the callers that remain.
func (d *RequestDeduplicator) Do(ctx context.Context, key string, fn func() (*DedupResult, error)) (*DedupResult, error) {
	d.mu.Lock()
	d.lastUsed[key] = time.Now()
	d.mu.Unlock()

	flight := d.group.DoChan(key, func() (any, error) {
		return d.runFlight(key, fn)
	})

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-flight:
		if res.Err != nil {
			return nil, res.Err
		}
		result, _ := res.Val.(*DedupResult)
		return result.Clone(), nil
	}
}

func (d *RequestDeduplicator) runFlight(key string, fn func() (*DedupResult, error)) (result *DedupResult, err error) {
	d.mu.Lock()
	d.pending[key] = struct{}{}
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.pending, key)
		d.mu.Unlock()
		// The flight has its own goroutine, where net/http cannot recover a panic and the process would exit.
		if p := recover(); p != nil {
			slog.Error("panic in deduplicated request", "panic", p, "stack", string(debug.Stack()))
			err = fmt.Errorf("panic in deduplicated request: %v", p)
		}
	}()
	return fn()
}

// Size returns the number of requests currently in flight.
func (d *RequestDeduplicator) Size() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.pending)
}

// Cleanup removes expired entries from the lastUsed map.
func (d *RequestDeduplicator) Cleanup() {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := time.Now()
	for key, lastUsed := range d.lastUsed {
		if now.Sub(lastUsed) > d.window*2 {
			delete(d.lastUsed, key)
		}
	}
}

// BuildDedupKey creates a deduplication key from request attributes.
func BuildDedupKey(userID, method, path string, body []byte) string {
	hash := sha256.Sum256(body)
	bodyHash := hex.EncodeToString(hash[:8])
	return userID + ":" + method + ":" + path + ":" + bodyHash
}

// UserIDExtractor extracts a user ID from a request.
type UserIDExtractor func(r *http.Request) string

// DedupMiddleware creates middleware that deduplicates requests.
// The userIDExtractor should return the user ID, or empty string to skip deduplication.
func DedupMiddleware(dedup *RequestDeduplicator, userIDExtractor UserIDExtractor) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Extract user ID
			userID := userIDExtractor(r)
			if userID == "" {
				// Skip deduplication
				next.ServeHTTP(w, r)
				return
			}

			// Read and store the body
			var body []byte
			if r.Body != nil {
				body, _ = io.ReadAll(r.Body)
				_ = r.Body.Close()
			}

			// Build dedup key
			key := BuildDedupKey(userID, r.Method, r.URL.Path, body)

			// Execute with deduplication
			result, err := dedup.Do(r.Context(), key, func() (*DedupResult, error) {
				// Create a new request with the body
				newReq := CreateDedupRequest(r, body)

				// Capture the response into a buffer only — do not write to the
				// real ResponseWriter here. DedupMiddleware writes once below
				// for every waiter (including the leader).
				rec := &responseRecorder{
					header:     make(http.Header),
					body:       &bytes.Buffer{},
					statusCode: http.StatusOK,
				}

				next.ServeHTTP(rec, newReq)

				return &DedupResult{
					Body:       rec.body.Bytes(),
					StatusCode: rec.statusCode,
					Headers:    rec.Header().Clone(),
				}, nil
			})

			if err != nil {
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}

			if result != nil {
				// Write the cached response
				for k, v := range result.Headers {
					for _, vv := range v {
						w.Header().Add(k, vv)
					}
				}
				w.WriteHeader(result.StatusCode)
				if ct := w.Header().Get("Content-Type"); ct != "" {
					w.Header().Set("Content-Type", ct)
				}
				if _, err := w.Write(result.Body); err != nil {
					slog.ErrorContext(r.Context(), "dedup response write failed", "error", err)
				}
			}
		})
	}
}

// CreateDedupRequest creates a new request with the given body.
func CreateDedupRequest(original *http.Request, body []byte) *http.Request {
	newReq := original.Clone(original.Context())
	newReq.Body = io.NopCloser(bytes.NewReader(body))
	newReq.ContentLength = int64(len(body))
	return newReq
}

// responseRecorder captures the response for deduplication without writing
// through to the client ResponseWriter (avoids double-write when the
// middleware later replays DedupResult).
type responseRecorder struct {
	header     http.Header
	body       *bytes.Buffer
	statusCode int
	written    bool
}

func (r *responseRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *responseRecorder) WriteHeader(statusCode int) {
	if !r.written {
		r.statusCode = statusCode
		r.written = true
	}
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.written {
		r.WriteHeader(http.StatusOK)
	}
	return r.body.Write(b)
}
