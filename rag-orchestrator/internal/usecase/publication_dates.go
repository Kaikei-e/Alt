package usecase

import (
	"context"
	"log/slog"
	"time"

	"rag-orchestrator/internal/domain"
)

// lookUpPublicationDates returns the known publication dates of the articles.
func lookUpPublicationDates(ctx context.Context, dates domain.PublicationDates, articleIDs []string, logger *slog.Logger) map[string]time.Time {
	if len(articleIDs) == 0 {
		return nil
	}
	if dates == nil {
		logger.Error("publication_dates_unwired",
			slog.String("degraded_mode", "undated_contexts"),
			slog.Int("articles", len(articleIDs)))
		return nil
	}
	return dates.PublicationDates(ctx, articleIDs)
}

// datelineOf formats an article's publication date, or "" when it is unknown.
func datelineOf(dates map[string]time.Time, articleID string) string {
	at, ok := dates[articleID]
	if !ok {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// withoutKnownOutsiders drops the contexts whose article is known to have been
// published outside the period. The search index can still hold an older date
// for an article, and does not filter at all when it is down.
func withoutKnownOutsiders(contexts []ContextItem, dates map[string]time.Time, period domain.Period, logger *slog.Logger) []ContextItem {
	kept := make([]ContextItem, 0, len(contexts))
	for _, c := range contexts {
		if at, known := dates[c.ArticleID]; !known || period.Contains(at) {
			kept = append(kept, c)
		}
	}
	if len(kept) < len(contexts) {
		logger.Info("contexts_outside_period_dropped",
			slog.Int("dropped", len(contexts)-len(kept)),
			slog.Int("kept", len(kept)))
	}
	return kept
}

func contextArticleIDs(contexts []ContextItem) []string {
	ids := make([]string, len(contexts))
	for i, c := range contexts {
		ids[i] = c.ArticleID
	}
	return ids
}
