package handler

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRequestDeduplicator(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)

	assert.NotNil(t, dedup)
}

func TestRequestDeduplicator_BuildDedupKey(t *testing.T) {
	tests := []struct {
		name     string
		userID   string
		method   string
		path     string
		body     []byte
		expected string
	}{
		{
			name:   "basic key",
			userID: "user123",
			method: "POST",
			path:   "/api/feed_stats",
			body:   []byte(`{}`),
		},
		{
			name:   "with body",
			userID: "user456",
			method: "POST",
			path:   "/api/query",
			body:   []byte(`{"query": "test"}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := BuildDedupKey(tt.userID, tt.method, tt.path, tt.body)

			assert.Contains(t, key, tt.userID)
			assert.Contains(t, key, tt.method)
			assert.Contains(t, key, tt.path)
		})
	}
}

func TestRequestDeduplicator_SameKeyForSameInput(t *testing.T) {
	key1 := BuildDedupKey("user123", "POST", "/api/test", []byte(`{"data": "test"}`))
	key2 := BuildDedupKey("user123", "POST", "/api/test", []byte(`{"data": "test"}`))

	assert.Equal(t, key1, key2)
}

func TestRequestDeduplicator_DifferentKeyForDifferentInput(t *testing.T) {
	key1 := BuildDedupKey("user123", "POST", "/api/test", []byte(`{"data": "test1"}`))
	key2 := BuildDedupKey("user123", "POST", "/api/test", []byte(`{"data": "test2"}`))

	assert.NotEqual(t, key1, key2)
}

func TestRequestDeduplicator_Do_SingleRequest(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	executed := false

	result, err := dedup.Do(t.Context(), "key1", func() (*DedupResult, error) {
		executed = true
		return &DedupResult{
			Body:       []byte("response"),
			StatusCode: http.StatusOK,
			Headers:    make(http.Header),
		}, nil
	})

	require.NoError(t, err)
	assert.True(t, executed)
	assert.Equal(t, []byte("response"), result.Body)
	assert.Equal(t, http.StatusOK, result.StatusCode)
}

func TestRequestDeduplicator_Do_DeduplicatesConcurrent(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var executionCount int32
	var wg sync.WaitGroup

	// Gate all goroutines so they call Do concurrently rather than racing to
	// start first (which would just serialize them one at a time and defeat
	// the point of the test even with the in-fn sleep below).
	start := make(chan struct{})

	// Simulate 5 concurrent requests with the same key
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := dedup.Do(t.Context(), "same-key", func() (*DedupResult, error) {
				atomic.AddInt32(&executionCount, 1)
				time.Sleep(50 * time.Millisecond) // Simulate work
				return &DedupResult{
					Body:       []byte("response"),
					StatusCode: http.StatusOK,
					Headers:    make(http.Header),
				}, nil
			})
			assert.NoError(t, err)
			assert.Equal(t, []byte("response"), result.Body)
		}()
	}

	close(start)
	wg.Wait()

	// Only one execution should have happened
	assert.Equal(t, int32(1), executionCount)
}

// TestRequestDeduplicator_Do_MoreThanTenConcurrentWaitersAllGetResult guards
// against the old buffered-channel broadcast (capacity 10, select-default)
// which silently dropped the result for the 11th+ concurrent waiter. With
// singleflight, every waiter — regardless of count — must observe the exact
// same, non-nil result.
func TestRequestDeduplicator_Do_MoreThanTenConcurrentWaitersAllGetResult(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var executionCount int32

	const waiterCount = 25
	var wg sync.WaitGroup
	results := make([]*DedupResult, waiterCount)
	errs := make([]error, waiterCount)

	// Gate all goroutines so they call Do concurrently rather than racing to
	// start first (which would just serialize them one at a time).
	start := make(chan struct{})

	for i := 0; i < waiterCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			result, err := dedup.Do(t.Context(), "same-key-many-waiters", func() (*DedupResult, error) {
				atomic.AddInt32(&executionCount, 1)
				time.Sleep(50 * time.Millisecond) // Simulate work so all waiters queue up.
				return &DedupResult{
					Body:       []byte("shared-response"),
					StatusCode: http.StatusOK,
					Headers:    make(http.Header),
				}, nil
			})
			results[idx] = result
			errs[idx] = err
		}(i)
	}

	close(start)
	wg.Wait()

	assert.Equal(t, int32(1), executionCount, "fn must execute exactly once regardless of waiter count")

	for i := 0; i < waiterCount; i++ {
		require.NoError(t, errs[i], "waiter %d must not receive an error", i)
		require.NotNil(t, results[i], "waiter %d must receive a non-nil result (11th+ waiter previously got nil)", i)
		assert.Equal(t, []byte("shared-response"), results[i].Body, "waiter %d must receive the shared result body", i)
		assert.Equal(t, http.StatusOK, results[i].StatusCode)
	}
}

func TestRequestDeduplicator_Do_DifferentKeysExecuteSeparately(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var executionCount int32
	var wg sync.WaitGroup
	start := make(chan struct{})

	// 5 requests with different keys
	for i := 0; i < 5; i++ {
		wg.Add(1)
		key := "key-" + string(rune('0'+i))
		go func(k string) {
			defer wg.Done()
			<-start
			_, err := dedup.Do(t.Context(), k, func() (*DedupResult, error) {
				atomic.AddInt32(&executionCount, 1)
				time.Sleep(10 * time.Millisecond)
				return &DedupResult{
					Body:       []byte("response"),
					StatusCode: http.StatusOK,
					Headers:    make(http.Header),
				}, nil
			})
			assert.NoError(t, err)
		}(key)
	}

	close(start)
	wg.Wait()

	// All 5 should have executed
	assert.Equal(t, int32(5), executionCount)
}

func TestRequestDeduplicator_Do_AllReceiveSameResult(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var wg sync.WaitGroup
	results := make(chan *DedupResult, 5)
	start := make(chan struct{})

	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, _ := dedup.Do(t.Context(), "same-key", func() (*DedupResult, error) {
				time.Sleep(50 * time.Millisecond)
				return &DedupResult{
					Body:       []byte("shared-result"),
					StatusCode: http.StatusOK,
					Headers:    make(http.Header),
				}, nil
			})
			results <- result
		}()
	}

	close(start)
	wg.Wait()
	close(results)

	// All 5 goroutines must have received a result, and all results should
	// be identical.
	received := 0
	for result := range results {
		received++
		assert.Equal(t, []byte("shared-result"), result.Body)
		assert.Equal(t, http.StatusOK, result.StatusCode)
	}
	assert.Equal(t, 5, received, "every waiter must receive a result")
}

func TestRequestDeduplicator_Do_AllReceiveError(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	start := make(chan struct{})

	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := dedup.Do(t.Context(), "same-key", func() (*DedupResult, error) {
				time.Sleep(50 * time.Millisecond)
				return nil, http.ErrHandlerTimeout
			})
			errs <- err
		}()
	}

	close(start)
	wg.Wait()
	close(errs)

	// All 5 goroutines must have received the same error.
	received := 0
	for err := range errs {
		received++
		assert.Equal(t, http.ErrHandlerTimeout, err)
	}
	assert.Equal(t, 5, received, "every waiter must receive an error")
}

func TestRequestDeduplicator_Cleanup_RemovesExpiredEntries(t *testing.T) {
	dedup := NewRequestDeduplicator(50 * time.Millisecond)

	// Execute a request
	_, err := dedup.Do(t.Context(), "key1", func() (*DedupResult, error) {
		return &DedupResult{Body: []byte("test")}, nil
	})
	require.NoError(t, err)

	// Do() is synchronous and removes the key from `pending` (what Size()
	// reports) as soon as it returns, so Size() is already 0 here — it does
	// not exercise Cleanup() at all. Cleanup() actually operates on
	// `lastUsed`, which has no public accessor, so this whitebox check reads
	// the unexported field directly (same package) to assert the real
	// precondition: the completed key's timestamp must be recorded.
	dedup.mu.Lock()
	lastUsedCount := len(dedup.lastUsed)
	dedup.mu.Unlock()
	require.Equal(t, 1, lastUsedCount, "lastUsed must record the completed key before Cleanup runs")

	// Wait past window*2 (100ms) so the entry is eligible for cleanup.
	time.Sleep(150 * time.Millisecond)
	dedup.Cleanup()

	dedup.mu.Lock()
	lastUsedCount = len(dedup.lastUsed)
	dedup.mu.Unlock()
	assert.Equal(t, 0, lastUsedCount, "Cleanup must evict lastUsed entries older than window*2")

	// No requests are in flight, so Size() (pending count) is 0 throughout.
	assert.Equal(t, 0, dedup.Size())
}

func TestRequestDeduplicator_Size(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)

	assert.Equal(t, 0, dedup.Size())
}

func TestDedupResult_Clone(t *testing.T) {
	original := &DedupResult{
		Body:       []byte("original"),
		StatusCode: http.StatusOK,
		Headers:    make(http.Header),
	}
	original.Headers.Set("X-Custom", "value")

	clone := original.Clone()

	// Should have same values
	assert.Equal(t, original.Body, clone.Body)
	assert.Equal(t, original.StatusCode, clone.StatusCode)
	assert.Equal(t, original.Headers.Get("X-Custom"), clone.Headers.Get("X-Custom"))

	// Should be independent copies
	clone.Body[0] = 'X'
	assert.NotEqual(t, original.Body, clone.Body)
}

func TestDedupMiddleware_Integration(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var callCount int32

	// Backend handler that counts calls
	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&callCount, 1)
		time.Sleep(50 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("response"))
	})

	// Create middleware
	handler := DedupMiddleware(dedup, func(r *http.Request) string {
		return "test-user"
	})(backend)

	// Concurrent requests
	var wg sync.WaitGroup
	bodies := make([]string, 5)
	start := make(chan struct{})
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/test", bytes.NewReader([]byte(`{}`)))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusOK, rec.Code)
			bodies[i] = rec.Body.String()
		}(i)
	}

	close(start)
	wg.Wait()

	// Backend should only be called once
	assert.Equal(t, int32(1), callCount)
	for _, body := range bodies {
		assert.Equal(t, "response", body)
	}
}

func TestDedupMiddleware_NoDoubleWrite(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)

	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Test", "1")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("once"))
	})

	handler := DedupMiddleware(dedup, func(r *http.Request) string {
		return "user-1"
	})(backend)

	req := httptest.NewRequestWithContext(t.Context(), "POST", "/api/test", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, "once", rec.Body.String())
	assert.Equal(t, "1", rec.Header().Get("X-Test"))
}

func TestDedupMiddleware_PassesThroughNonDedupable(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)
	var callCount int32

	backend := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&callCount, 1)
		w.WriteHeader(http.StatusOK)
	})

	// Create middleware that returns empty user ID for GET requests
	handler := DedupMiddleware(dedup, func(r *http.Request) string {
		if r.Method == "GET" {
			return "" // Don't deduplicate
		}
		return "test-user"
	})(backend)

	// GET requests should not be deduplicated
	for i := 0; i < 3; i++ {
		req := httptest.NewRequestWithContext(t.Context(), "GET", "/api/test", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}

	// All 3 calls should go through
	assert.Equal(t, int32(3), callCount)
}

func TestCreateDedupRequest(t *testing.T) {
	body := []byte(`{"test": "data"}`)
	originalReq := httptest.NewRequestWithContext(t.Context(), "POST", "/api/test", bytes.NewReader(body))
	originalReq.Header.Set("Content-Type", "application/json")

	// Read body to simulate it being consumed
	_, err := io.ReadAll(originalReq.Body)
	require.NoError(t, err)

	// Create new request with stored body
	newReq := CreateDedupRequest(originalReq, body)

	require.NotNil(t, newReq)
	assert.Equal(t, "POST", newReq.Method)
	assert.Equal(t, "/api/test", newReq.URL.Path)
	assert.Equal(t, "application/json", newReq.Header.Get("Content-Type"))

	// Body should be readable
	readBody, err := io.ReadAll(newReq.Body)
	require.NoError(t, err)
	assert.Equal(t, body, readBody)
}
