package driver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/meilisearch/meilisearch-go"
)

func TestMeilisearchDriver_ListUntaggedDocumentIDs_RequestsOnePageOfIDs(t *testing.T) {
	var path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"results":[{"id":"a"},{"id":"b"}],"offset":4,"limit":2,"total":9}`)
	}))
	defer srv.Close()
	d := NewMeilisearchDriver(meilisearch.New(srv.URL), "articles")

	got, err := d.ListUntaggedDocumentIDs(context.Background(), 4, 2)
	if err != nil {
		t.Fatalf("ListUntaggedDocumentIDs() error = %v", err)
	}

	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("ids = %v, want [a b]", got)
	}
	if path != "/indexes/articles/documents/fetch" {
		t.Errorf("path = %q, want the read-only document fetch endpoint", path)
	}
	if body["filter"] != "tags IS EMPTY" || body["offset"] != 4.0 || body["limit"] != 2.0 {
		t.Errorf("request = %v, want filter %q, offset 4, limit 2", body, "tags IS EMPTY")
	}
}

func TestMeilisearchDriver_ListUntaggedDocumentIDs_ReportsRejectedRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"invalid key","code":"invalid_api_key","type":"auth"}`)
	}))
	defer srv.Close()
	d := NewMeilisearchDriver(meilisearch.New(srv.URL), "articles")

	if ids, err := d.ListUntaggedDocumentIDs(context.Background(), 0, 2); err == nil {
		t.Fatalf("ListUntaggedDocumentIDs() = %v, nil error; want the rejection to surface", ids)
	}
}
