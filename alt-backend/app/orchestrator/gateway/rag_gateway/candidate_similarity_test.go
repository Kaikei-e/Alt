package rag_gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"alt/orchestrator/port/reading_connection_port"
)

const (
	testUser = "11111111-2222-3333-4444-555555555555"
	testSeed = "6f1a2f7e-1f1e-4c2a-9a3e-5b6c7d8e9f01"
)

func newTestGateway(t *testing.T, h http.HandlerFunc) (*CandidateSimilarityGateway, *int32) {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	gw, err := NewCandidateSimilarityGateway(srv.URL, WithBearerToken("tok"))
	if err != nil {
		t.Fatalf("new gateway: %v", err)
	}
	return gw, &calls
}

func TestFindSimilarAmong_MapsResponseAndSendsRequest(t *testing.T) {
	gw, calls := newTestGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/rag/candidate-similarity" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		if body["user_id"] != testUser || body["seed_article_id"] != testSeed || body["representation"] != "chunk_mean" {
			t.Errorf("unexpected body %v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"seed_indexed":true,"candidates_without_embedding":1,"results":[{"article_id":"a","similarity":0.9},{"article_id":"b","similarity":0.5}]}`))
	})
	got, err := gw.FindSimilarAmong(context.Background(), testUser, testSeed, []string{"a", "b", "c"}, reading_connection_port.RepresentationChunkMean)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !got.SeedIndexed || got.CandidatesWithoutEmbedding != 1 || len(got.Results) != 2 ||
		got.Results[0].ArticleID != "a" || got.Results[0].Similarity != 0.9 {
		t.Errorf("unexpected result %+v", got)
	}
	if *calls != 1 {
		t.Errorf("calls = %d", *calls)
	}
}

func TestFindSimilarAmong_NoCallCases(t *testing.T) {
	tooMany := make([]string, reading_connection_port.MaxCandidates+1)
	for i := range tooMany {
		tooMany[i] = strconv.Itoa(i)
	}
	tests := []struct {
		name       string
		user, seed string
		cands      []string
		rep        string
		wantErr    error
	}{
		{"empty candidates", testUser, testSeed, nil, "first_chunk", nil},
		{"too many", testUser, testSeed, tooMany, "first_chunk", reading_connection_port.ErrTooManyCandidates},
		{"blank user", " ", testSeed, []string{"a"}, "first_chunk", reading_connection_port.ErrInvalidRequest},
		{"blank seed", testUser, "", []string{"a"}, "first_chunk", reading_connection_port.ErrInvalidRequest},
		{"bad representation", testUser, testSeed, []string{"a"}, "mean", reading_connection_port.ErrInvalidRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw, calls := newTestGateway(t, func(http.ResponseWriter, *http.Request) {})
			got, err := gw.FindSimilarAmong(context.Background(), tt.user, tt.seed, tt.cands, tt.rep)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && (len(got.Results) != 0 || got.SeedIndexed) {
				t.Errorf("want empty result, got %+v", got)
			}
			if *calls != 0 {
				t.Errorf("provider called %d times", *calls)
			}
		})
	}
}

func TestFindSimilarAmong_StatusMapping(t *testing.T) {
	tests := []struct {
		status  int
		body    string
		wantErr error
	}{
		{http.StatusBadRequest, `{"error":"invalid"}`, reading_connection_port.ErrInvalidRequest},
		{http.StatusUnauthorized, `{}`, reading_connection_port.ErrUnauthorized},
		{http.StatusInternalServerError, `{}`, reading_connection_port.ErrUnavailable},
		{http.StatusBadGateway, `{}`, reading_connection_port.ErrUnavailable},
		{http.StatusOK, `not json`, reading_connection_port.ErrUnavailable},
		{http.StatusNotFound, `{}`, reading_connection_port.ErrUnavailable},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.status)+tt.body, func(t *testing.T) {
			gw, _ := newTestGateway(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, err := gw.FindSimilarAmong(context.Background(), testUser, testSeed, []string{"a"}, "first_chunk")
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestFindSimilarAmong_TransportErrorIsUnavailable(t *testing.T) {
	gw, err := NewCandidateSimilarityGateway("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = gw.FindSimilarAmong(context.Background(), testUser, testSeed, []string{"a"}, "first_chunk")
	if !errors.Is(err, reading_connection_port.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) {
		t.Errorf("underlying transport error not wrapped: %v", err)
	}
}
