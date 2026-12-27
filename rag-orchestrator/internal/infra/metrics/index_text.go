package metrics

import (
	"context"
	"log/slog"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var indexTextDropped = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: namespace,
	Subsystem: "index",
	Name:      "text_dropped_total",
	Help: "Article texts that were not indexed because the index holds one that was, " +
		"or may have been, saved later, or because they have nothing to search, by reason.",
}, []string{"reason"})

// IndexTextDrops makes every dropped text visible as a log line and a count.
type IndexTextDrops struct {
	logger *slog.Logger
}

// NewIndexTextDrops creates one series per reason, so that a rate does not miss the first drop.
func NewIndexTextDrops(logger *slog.Logger, reasons ...string) *IndexTextDrops {
	for _, reason := range reasons {
		indexTextDropped.WithLabelValues(reason)
	}
	return &IndexTextDrops{logger: logger}
}

func (d *IndexTextDrops) RecordDroppedText(ctx context.Context, articleID, reason string, savedAt *time.Time, heldAt time.Time) {
	indexTextDropped.WithLabelValues(reason).Inc()
	d.logger.WarnContext(ctx, "index_text_dropped",
		slog.String("article_id", articleID),
		slog.String("reason", reason),
		slog.Any("saved_at", savedAt),
		slog.Time("held_at", heldAt),
	)
}
