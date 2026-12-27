package rag_http_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	rag_http "rag-orchestrator/internal/adapter/rag_http"
	"rag-orchestrator/internal/domain"
	"rag-orchestrator/internal/domain/authcontext"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// search-indexer requires user_id on /v1/search to scope hits to the
// authenticated user's documents (Meilisearch user_id = "..."). Empty user_id
// must fail fast to avoid unscoped search.
const userJWT = "user-jwt-header.user-jwt-claims.user-jwt-signature"

func withUserJWT() context.Context {
	return authcontext.WithJWT(context.Background(), userJWT)
}

func TestSearchIndexerClient_Search_SendsUserID(t *testing.T) {
	var got url.Values
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		gotToken = r.Header.Get("X-Alt-Backend-Token")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"query":"q","hits":[{"id":"a1","title":"T","content":"C","tags":["iran","oil"]}]}`))
	}))
	defer srv.Close()

	client := rag_http.NewSearchIndexerClient(srv.URL, srv.Client())
	hits, err := client.Search(withUserJWT(), "iran oil", "user-123")
	require.NoError(t, err)

	assert.Equal(t, "user-123", got.Get("user_id"), "user_id must be sent to scope search to user's documents")
	assert.Equal(t, userJWT, gotToken, "search-indexer verifies the user JWT against user_id")
	assert.Equal(t, "iran oil", got.Get("q"))
	require.Len(t, hits, 1)
	assert.Equal(t, []string{"iran", "oil"}, hits[0].Tags)
}

func TestSearchIndexerClient_Search_EmptyUserID_Fails(t *testing.T) {
	client := rag_http.NewSearchIndexerClient("https://search-indexer:9443", &http.Client{})
	_, err := client.Search(withUserJWT(), "iran oil", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user_id is required")
}

func TestSearchIndexerClient_SearchBM25_SendsUserID(t *testing.T) {
	var got url.Values
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		gotToken = r.Header.Get("X-Alt-Backend-Token")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"query":"q","hits":[{"id":"a1","title":"T","content":"C"}]}`))
	}))
	defer srv.Close()

	client := rag_http.NewSearchIndexerClient(srv.URL, srv.Client())
	results, err := client.SearchBM25(withUserJWT(), "iran oil", 10, "user-123")
	require.NoError(t, err)

	assert.Equal(t, "user-123", got.Get("user_id"), "user_id must be sent to scope BM25 search")
	assert.Equal(t, userJWT, gotToken, "search-indexer verifies the user JWT against user_id")
	assert.Equal(t, "iran oil", got.Get("q"))
	assert.Equal(t, "10", got.Get("limit"))
	require.Len(t, results, 1)
}

func TestSearchIndexerClient_SearchBM25_EmptyUserID_Fails(t *testing.T) {
	client := rag_http.NewSearchIndexerClient("https://search-indexer:9443", &http.Client{})
	_, err := client.SearchBM25(withUserJWT(), "iran oil", 10, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user_id is required")
}

// search-indexer answers a request without the user JWT with 401, which the
// retrieval stages only log as a degraded lexical leg. Refusing before the
// round-trip names the missing credential instead of a bare status code.
func TestSearchIndexerClient_MissingJWT_FailsBeforeSending(t *testing.T) {
	sent := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = true
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	client := rag_http.NewSearchIndexerClient(srv.URL, srv.Client())

	t.Run("Search", func(t *testing.T) {
		_, err := client.Search(context.Background(), "iran oil", "user-123")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "user JWT is required")
	})
	t.Run("SearchBM25", func(t *testing.T) {
		_, err := client.SearchBM25(context.Background(), "iran oil", 10, "user-123")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "user JWT is required")
	})
	assert.False(t, sent, "a request without the user JWT must never reach search-indexer")
}

func TestSearchIndexerClient_SearchPeriod_SendsBothEndsAsInclusiveInstants(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		_, _ = w.Write([]byte(`{"query":"AI","hits":[{"id":"a1","title":"T"}]}`))
	}))
	defer srv.Close()

	jst := time.FixedZone("JST", 9*60*60)
	results, err := rag_http.NewSearchIndexerClient(srv.URL, srv.Client()).SearchPeriod(withUserJWT(), "AI",
		domain.Period{From: time.Date(2026, 12, 7, 0, 0, 0, 0, jst), To: time.Date(2026, 12, 14, 0, 0, 0, 0, jst)},
		25, "user-123")
	require.NoError(t, err)

	assert.Equal(t, []domain.BM25SearchResult{{ArticleID: "a1", Title: "T", Rank: 1}}, results)
	assert.Equal(t, url.Values{
		"q": {"AI"}, "limit": {"25"}, "user_id": {"user-123"},
		"published_after": {"2026-12-06T15:00:00Z"}, "published_before": {"2026-12-13T14:59:59Z"},
	}, got)
}
