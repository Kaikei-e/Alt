package domain

import "time"

// SourcePublishedAt returns the publication date an article's source gave it, or nil when none is usable.
func SourcePublishedAt(onArticle, onFeedItem *time.Time, savedAt time.Time) *time.Time {
	at := onArticle
	if at == nil {
		at = onFeedItem
	}
	// Publishers re-date items they edit, so a date after the save is not when the saved article came out.
	if at == nil || at.IsZero() || at.After(savedAt) {
		return nil
	}
	return at
}
