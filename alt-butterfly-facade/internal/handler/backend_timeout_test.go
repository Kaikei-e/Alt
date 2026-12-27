package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt-butterfly-facade/internal/client"
)

// newSilentBackend accepts every request and answers only once release is closed.
func newSilentBackend(t *testing.T) (backend *httptest.Server, received chan struct{}, release chan struct{}) {
	t.Helper()
	received = make(chan struct{}, 8)
	release = make(chan struct{})
	backend = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		select {
		case <-release:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(backend.Close)
	return backend, received, release
}

func newUnaryRequest(ctx context.Context, t *testing.T, timeoutMs string, connect bool) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/alt.feeds.v2.FeedService/DoDedupThing", nil)
	req.Header.Set("X-Alt-Backend-Token", createTestToken(t, testPrivateKey))
	if timeoutMs != "" {
		req.Header.Set("Connect-Timeout-Ms", timeoutMs)
	}
	if connect {
		req.Header.Set("Connect-Protocol-Version", "1")
	}
	return req
}

func decodeCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), "body: %s", rec.Body.String())
	return body.Code
}

func TestBFFHandler_BackendTimeout_IsNotReportedAsUnreachable(t *testing.T) {
	cases := map[string]struct {
		config   BFFConfig
		connect  bool
		wantCode string
	}{
		"connect":             {config: BFFConfig{EnableErrorNormalization: true}, connect: true, wantCode: "deadline_exceeded"},
		"connect with dedup":  {config: BFFConfig{EnableDedup: true, DedupWindow: time.Second}, connect: true, wantCode: "deadline_exceeded"},
		"normalized response": {config: BFFConfig{EnableErrorNormalization: true}, wantCode: CodeGatewayTimeout},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			backend, _, release := newSilentBackend(t)
			defer close(release)
			handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, tc.config)
			handler.defaultTimeout = 2 * time.Second

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, newUnaryRequest(t.Context(), t, "50", tc.connect))

			assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
			assert.Equal(t, tc.wantCode, decodeCode(t, rec))
		})
	}
}

func TestBFFHandler_UnreachableBackend_StaysUnavailable(t *testing.T) {
	backend := httptest.NewServer(http.NotFoundHandler())
	backend.Close()
	handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, BFFConfig{EnableErrorNormalization: true})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, newUnaryRequest(t.Context(), t, "2000", true))

	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.Equal(t, "unavailable", decodeCode(t, rec))
}

func TestBFFHandler_Dedup_WaiterLeavesAtItsOwnDeadline(t *testing.T) {
	backend, received, release := newSilentBackend(t)
	handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, BFFConfig{EnableDedup: true, DedupWindow: time.Second})

	leaderRec := httptest.NewRecorder()
	leaderDone := make(chan struct{})
	leaderReq := newUnaryRequest(t.Context(), t, "", true)
	go func() {
		defer close(leaderDone)
		handler.ServeHTTP(leaderRec, leaderReq)
	}()
	<-received

	waiterRec := httptest.NewRecorder()
	waiterDone := make(chan struct{})
	waiterReq := newUnaryRequest(t.Context(), t, "50", true)
	go func() {
		defer close(waiterDone)
		handler.ServeHTTP(waiterRec, waiterReq)
	}()

	select {
	case <-waiterDone:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("the waiter asked for 50 ms and is still waiting after 3 s")
	}
	assert.Equal(t, http.StatusGatewayTimeout, waiterRec.Code)
	assert.Equal(t, "deadline_exceeded", decodeCode(t, waiterRec))

	close(release)
	<-leaderDone
	assert.Equal(t, http.StatusOK, leaderRec.Code, "the shared call must outlive a waiter that gave up")
}

func TestBFFHandler_Dedup_DisconnectedLeaderStopsWaiting(t *testing.T) {
	backend, received, release := newSilentBackend(t)
	defer close(release)
	handler := createTestBFFHandlerWithBackend(t, backend.URL, testPublicKey, BFFConfig{EnableDedup: true, DedupWindow: time.Second})

	ctx, hangUp := context.WithCancel(t.Context())
	req := newUnaryRequest(ctx, t, "", true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(httptest.NewRecorder(), req)
	}()
	<-received
	hangUp()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the handler still waits for the backend 3 s after its caller hung up")
	}
}

func TestRequestDeduplicator_Do_PanicBecomesAnError(t *testing.T) {
	dedup := NewRequestDeduplicator(100 * time.Millisecond)

	_, err := dedup.Do(t.Context(), "key1", func() (*DedupResult, error) { panic("boom") })

	require.ErrorContains(t, err, "boom")
	assert.Equal(t, 0, dedup.Size())
}

func TestProxyHandler_BackendTimeout_IsNotReportedAsUnreachable(t *testing.T) {
	backend, _, release := newSilentBackend(t)
	defer close(release)
	backendClient := client.NewBackendClientWithTransport(backend.URL, 2*time.Second, 2*time.Second, http.DefaultTransport)
	handler := NewProxyHandler(backendClient, testPublicKey, "auth-hub", "alt-backend", nil, 2*time.Second, 2*time.Second)

	for _, connect := range []bool{true, false} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, newUnaryRequest(t.Context(), t, "50", connect))

		assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
		if connect {
			assert.Equal(t, "deadline_exceeded", decodeCode(t, rec))
		}
	}
}
