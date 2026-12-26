package domain

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSourcePublishedAt(t *testing.T) {
	saved := time.Date(2026, 3, 26, 12, 0, 0, 0, time.UTC)
	january := time.Date(2026, 1, 15, 6, 0, 0, 0, time.UTC)
	february := time.Date(2026, 2, 3, 9, 30, 0, 0, time.UTC)
	afterSave := saved.Add(time.Second)

	tests := []struct {
		name       string
		onArticle  *time.Time
		onFeedItem *time.Time
		want       *time.Time
	}{
		{name: "article row", onArticle: &february, want: &february},
		{name: "feed item when the article row has none", onFeedItem: &january, want: &january},
		{name: "article row wins", onArticle: &february, onFeedItem: &january, want: &february},
		{name: "published at the moment of the save", onFeedItem: &saved, want: &saved},
		{name: "feed item re-dated after the save", onFeedItem: &afterSave},
		{name: "article row dated after the save", onArticle: &afterSave, onFeedItem: &january},
		{name: "feed item without a date", onFeedItem: &time.Time{}},
		{name: "nothing recorded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, SourcePublishedAt(tt.onArticle, tt.onFeedItem, saved))
		})
	}
}
