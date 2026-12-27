package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"search-indexer/domain"
)

func TestIndexLateTags_FailedWriteIsReportedAndRetried(t *testing.T) {
	article, err := domain.NewArticle("a1", "Title", "Content", []string{"solar"}, time.Now(), "user")
	if err != nil {
		t.Fatalf("NewArticle: %v", err)
	}
	down := errors.New("search engine unavailable")
	engine := &mockSearchEngineForIndexing{err: down, untaggedIDs: []string{"a1"}}
	u := NewIndexArticlesUsecase(&mockArticleRepo{articles: []*domain.Article{article}}, engine, nil)

	if n, err := u.IndexLateTags(context.Background(), 10); n != 0 || !errors.Is(err, down) {
		t.Errorf("IndexLateTags() = %d, %v, want 0, %v", n, err, down)
	}

	engine.err = nil
	if n, err := u.IndexLateTags(context.Background(), 10); n != 1 || err != nil {
		t.Errorf("IndexLateTags() after recovery = %d, %v, want 1, nil", n, err)
	}
}
