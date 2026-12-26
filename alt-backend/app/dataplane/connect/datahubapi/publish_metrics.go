package datahubapi

import (
	"context"
	"sync"
	"time"

	"alt/shared/port/event_publisher_port"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// A reader waits for ArchiveArticle, so a stuck mq-hub gets far less than the client's own 30s.
const articlePublishTimeout = 2 * time.Second

// publishArticleSaved announces a stored article; a failure is counted rather than returned because the sweeps catch up.
func (h *Handler) publishArticleSaved(ctx context.Context, created bool, event event_publisher_port.ArticleCreatedEvent) {
	if h.eventPublisher == nil {
		panic("datahubapi: event_publisher_port.EventPublisherPort is nil — " +
			"saving an article is where mq-hub learns about it; " +
			"wire it at the composition root, and wire a disabled publisher to turn it off " +
			"(see .claude/rules/di-wiring.md)")
	}
	if !h.eventPublisher.IsEnabled() {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), articlePublishTimeout)
	defer cancel()

	var err error
	eventType := "article_created"
	if created {
		err = h.eventPublisher.PublishArticleCreated(ctx, event)
	} else {
		eventType = "article_updated"
		err = h.eventPublisher.PublishArticleUpdated(ctx, event_publisher_port.ArticleUpdatedEvent(event))
	}
	if err != nil {
		h.logger.WarnContext(ctx, "failed to publish saved article (non-fatal)",
			"event_type", eventType, "article_id", event.ArticleID, "error", err)
		recordArticlePublishFailure(ctx, eventType)
	}
}

// publishArticleSaved sends ArticleCreated / ArticleUpdated to mq-hub as a
// fire-and-forget side effect: a failure is logged WARN and the RPC still
// answers success, because the durable article write already landed and a
// hard-fail here would reject a good ingest. That trade-off is deliberate
// (a proper outbox for these publishes is the larger fix, tracked separately),
// but a silent WARN alone means a sustained mq-hub outage drains downstream
// summarisation/indexing with nothing in the metrics to alert on. This counter
// makes the loss observable: a non-zero rate is the signal.
var (
	publishMetricsOnce          sync.Once
	articlePublishFailedCounter metric.Int64Counter
)

func initPublishMetrics() {
	publishMetricsOnce.Do(func() {
		meter := otel.Meter("alt-data-hub.datahubapi")
		articlePublishFailedCounter, _ = meter.Int64Counter(
			"alt_datahub_article_publish_failed_total",
			metric.WithDescription("Saved-article mq-hub publishes that failed (fire-and-forget, RPC still succeeded), labeled by event type"),
		)
	})
}

// recordArticlePublishFailure increments the fire-and-forget publish-failure
// counter. eventType is "article_created" or "article_updated".
func recordArticlePublishFailure(ctx context.Context, eventType string) {
	initPublishMetrics()
	if articlePublishFailedCounter == nil {
		return
	}
	articlePublishFailedCounter.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", eventType)))
}
