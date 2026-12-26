// Package consumer provides Redis Streams consumer for pre-processor.
package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// Config holds consumer configuration.
type Config struct {
	// RedisURL is the Redis connection URL.
	RedisURL string
	// RedisPassword is the authentication password for Redis, loaded from REDIS_PASSWORD_FILE.
	RedisPassword string
	// GroupName is the consumer group name.
	GroupName string
	// ConsumerName is this consumer's name within the group.
	ConsumerName string
	// StreamKey is the Redis Stream key to consume from.
	StreamKey string
	// BatchSize is the number of messages to read at once.
	BatchSize int64
	// BlockTimeout is how long to block waiting for messages.
	BlockTimeout time.Duration
	// ClaimIdleTime is the idle time for claiming pending messages (Redis 8.4 CLAIM option).
	ClaimIdleTime time.Duration
	// Enabled determines if the consumer is active.
	Enabled bool
	// DLQStreamKey is the Redis Stream key where poison messages are routed
	// after exceeding MaxDeliveries. Must be separate from StreamKey so the
	// main consumer does not keep reprocessing dead letters.
	DLQStreamKey string
	// MaxDeliveries is the maximum number of times a single message may be
	// delivered before it is moved to the DLQ. Zero disables DLQ routing.
	// Malformed events move after maxMalformedDeliveries if that is lower.
	MaxDeliveries int64
	// DLQMaxLen caps the DLQ stream's length at XADD time. Zero or negative
	// falls back to defaultDLQMaxLen -- see effectiveDLQMaxLen.
	DLQMaxLen int64
}

// defaultDLQMaxLen bounds the DLQ stream when no cap is configured. Nothing
// else trims it: mq-hub's periodic XTRIM pass only walks the four live streams
// in domain.AllStreamKeys(), and no service consumes a DLQ. redis-streams runs
// maxmemory 1gb under noeviction where XADD is denyoom, so an unbounded DLQ
// carrying whole original payloads eventually rejects every producer's publish
// (compose/mq.yaml records that self-locking condition). The value matches
// mq-hub's STREAM_MAX_LEN so the DLQ can never outgrow the live stream it
// shadows.
const defaultDLQMaxLen int64 = 10000

// effectiveDLQMaxLen resolves the cap actually handed to XADD. An unset cap
// resolves to the bounded default rather than to "unbounded": bootstrap/wire.go
// builds Config as a struct literal, and an unbounded DLQ is precisely the
// failure mode this cap exists to prevent, so forgetting a field must not be
// able to reach it.
func (c Config) effectiveDLQMaxLen() int64 {
	if c.DLQMaxLen <= 0 {
		return defaultDLQMaxLen
	}
	return c.DLQMaxLen
}

const (
	// The longest outage on record kept events pending for 50 hours.
	downstreamOutageBudget = 72 * time.Hour
	maxMalformedDeliveries = 5

	defaultClaimIdleTime = 30 * time.Second
)

// DefaultConfig returns a default consumer configuration.
func DefaultConfig() Config {
	return Config{
		RedisURL:      "redis://localhost:6379",
		GroupName:     "pre-processor-group",
		ConsumerName:  "pre-processor-1",
		StreamKey:     "alt:events:articles",
		BatchSize:     10,
		BlockTimeout:  5 * time.Second,
		ClaimIdleTime: defaultClaimIdleTime,
		Enabled:       false,
		DLQStreamKey:  "alt:events:articles:dlq",
		MaxDeliveries: int64(downstreamOutageBudget / defaultClaimIdleTime),
		DLQMaxLen:     defaultDLQMaxLen,
	}
}

// Event represents a domain event from the stream.
type Event struct {
	// MessageID is the Redis Stream message ID.
	MessageID string
	// EventID is the unique event identifier.
	EventID string
	// EventType is the type of event.
	EventType string
	// Source is the service that produced the event.
	Source string
	// CreatedAt is when the event was created.
	CreatedAt time.Time
	// Payload is the event-specific data.
	Payload json.RawMessage
	// Metadata contains additional context.
	Metadata map[string]string
}

// ErrMalformedEvent marks an event no retry can fix; any other handler error counts as a downstream outage.
var ErrMalformedEvent = errors.New("malformed event")

// EventHandler processes events from the stream.
type EventHandler interface {
	// HandleEvent processes a single event, wrapping ErrMalformedEvent when the event itself is at fault.
	HandleEvent(ctx context.Context, event Event) error
}

// Consumer consumes events from Redis Streams.
type Consumer struct {
	client       *redis.Client
	config       Config
	handler      EventHandler
	logger       *slog.Logger
	shutdownOnce sync.Once
	shutdownChan chan struct{}
	// wg tracks the consume and reclaim loops so Stop can wait for them to
	// actually exit before closing the Redis client. Without it, Stop closing
	// the client races an in-flight XAck in processMessages: a message whose
	// handler already succeeded loses its XAck against the closed client and
	// is redelivered on restart. See .claude/rules/event-stream-consumer.md.
	wg sync.WaitGroup

	// dlqMu guards dlqAwaitingAck. sendToDLQ runs only from the single
	// reclaimLoop goroutine today, but the map is small and the lock cheap, so
	// guard it rather than depend on that staying true.
	dlqMu sync.Mutex
	// dlqAwaitingAck records message IDs whose DLQ copy is already durable but
	// whose XACK against the source stream has not landed yet. A later reclaim
	// sweep re-XACKs such a message instead of re-XADDing it, so a persistently
	// refused XACK cannot pile a duplicate payload into the DLQ every interval.
	// Bounded by dlqAwaitingAckMax; evicting an entry costs at most one
	// duplicate DLQ copy if that message is ever swept again.
	dlqAwaitingAck map[string]struct{}
}

// NewConsumer creates a new Redis Streams consumer.
func NewConsumer(config Config, handler EventHandler, logger *slog.Logger) (*Consumer, error) {
	if !config.Enabled {
		return &Consumer{config: config, logger: logger}, nil
	}

	opts, err := redis.ParseURL(config.RedisURL)
	if err != nil {
		return nil, err
	}
	if config.RedisPassword != "" {
		opts.Password = config.RedisPassword
	}

	client := redis.NewClient(opts)

	if logger == nil {
		logger = slog.Default()
	}

	return &Consumer{
		client:       client,
		config:       config,
		handler:      handler,
		logger:       logger,
		shutdownChan: make(chan struct{}),
	}, nil
}

// Start begins consuming events from the stream.
func (c *Consumer) Start(ctx context.Context) error {
	if !c.config.Enabled {
		c.logger.Info("consumer disabled, not starting")
		return nil
	}

	// Ensure consumer group exists
	if err := c.ensureConsumerGroup(ctx); err != nil {
		return err
	}

	c.logger.Info("starting consumer",
		"stream", c.config.StreamKey,
		"group", c.config.GroupName,
		"consumer", c.config.ConsumerName,
		"dlq_stream", c.config.DLQStreamKey,
		"max_deliveries", c.config.MaxDeliveries,
		"dlq_max_len", c.config.effectiveDLQMaxLen(),
	)

	c.wg.Add(2)
	go func() {
		defer c.wg.Done()
		c.consumeLoop(ctx)
	}()
	go func() {
		defer c.wg.Done()
		c.reclaimLoop(ctx)
	}()
	return nil
}

// Stop gracefully stops the consumer. It signals the consume and reclaim
// loops to exit, waits for them to actually return (so no XReadGroup /
// XAutoClaim / XAck is still in flight), and only then closes the Redis
// client. Closing the client before the loops drain would abort an in-flight
// XAck for a message whose handler already succeeded, silently redelivering
// it — the WaitGroup wait is what prevents that lost-ack race.
func (c *Consumer) Stop() {
	c.shutdownOnce.Do(func() {
		if c.shutdownChan != nil {
			close(c.shutdownChan)
		}
		c.wg.Wait()
		if c.client != nil {
			_ = c.client.Close()
		}
	})
}

// ensureConsumerGroup creates the consumer group if it doesn't exist.
func (c *Consumer) ensureConsumerGroup(ctx context.Context) error {
	err := c.client.XGroupCreateMkStream(ctx, c.config.StreamKey, c.config.GroupName, "0").Err()
	if err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	return nil
}

// consumeLoop continuously reads and processes events.
func (c *Consumer) consumeLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			c.logger.Info("consumer context cancelled, stopping")
			return
		case <-c.shutdownChan:
			c.logger.Info("consumer shutdown requested, stopping")
			return
		default:
			if err := c.readAndProcess(ctx); err != nil {
				c.logger.Error("error processing events", "error", err)
				time.Sleep(time.Second) // Back off on error
			}
		}
	}
}

// readAndProcess reads events from the stream and processes them.
// Uses Redis 8.4 XREADGROUP with CLAIM option for handling idle pending messages.
func (c *Consumer) readAndProcess(ctx context.Context) error {
	// Read new messages and claim idle pending messages in one command (Redis 8.4)
	streams, err := c.client.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    c.config.GroupName,
		Consumer: c.config.ConsumerName,
		Streams:  []string{c.config.StreamKey, ">"},
		Count:    c.config.BatchSize,
		Block:    c.config.BlockTimeout,
	}).Result()

	if errors.Is(err, redis.Nil) {
		// No messages available
		return nil
	}
	if err != nil {
		return err
	}

	for _, stream := range streams {
		c.processMessages(ctx, stream.Messages, nil)
	}

	return nil
}

// processMessages runs the handler over each message and ACKs it only once
// the handler reports success (durable side effect). Failed messages are
// left un-ACKed in the PEL so they are retried — either by this consumer on
// the next XREADGROUP idle-claim, or, if this consumer crashes first, by
// reclaimLoop's periodic XAUTOCLAIM sweep.
func (c *Consumer) processMessages(ctx context.Context, messages []redis.XMessage, deliveries map[string]int64) {
	for _, message := range messages {
		event := c.parseEvent(message)

		if err := c.handler.HandleEvent(ctx, event); err != nil {
			c.logger.Error("failed to process event",
				"message_id", message.ID,
				"event_type", event.EventType,
				"error", err,
			)
			// Don't ACK failed messages, they'll be retried
			c.deadLetterIfMalformed(ctx, message, deliveries[message.ID], err)
			continue
		}

		// Acknowledge successful processing
		if err := c.client.XAck(ctx, c.config.StreamKey, c.config.GroupName, message.ID).Err(); err != nil {
			c.logger.Error("failed to acknowledge message",
				"message_id", message.ID,
				"error", err,
			)
		}
	}
}

// reclaimLoop periodically sweeps the stream's pending entries list (PEL) via
// XAUTOCLAIM, reassigning to this consumer any message that has been idle
// (unacknowledged) for longer than ClaimIdleTime. Without this loop, messages
// left in the PEL by a crashed consumer are never redelivered — ClaimIdleTime
// would be dead configuration. See .claude/rules/event-stream-consumer.md.
func (c *Consumer) reclaimLoop(ctx context.Context) {
	interval := c.config.ClaimIdleTime
	if interval <= 0 {
		interval = 30 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			c.logger.Info("reclaim loop context cancelled, stopping")
			return
		case <-c.shutdownChan:
			c.logger.Info("reclaim loop shutdown requested, stopping")
			return
		case <-ticker.C:
			if err := c.reclaimPending(ctx); err != nil {
				c.logger.Error("error reclaiming pending messages", "error", err)
			}
		}
	}
}

// reclaimPending runs a full XAUTOCLAIM cursor sweep — looping until Redis
// returns the "0-0" cursor — claiming every pending entry idle for longer
// than ClaimIdleTime. Claiming increments each message's delivery counter
// (Redis semantics), so poison messages eventually cross MaxDeliveries and
// get routed to the DLQ instead of cycling through reclaim forever;
// everything else is processed exactly like a freshly-read message.
func (c *Consumer) reclaimPending(ctx context.Context) error {
	cursor := "0-0"
	for {
		messages, next, err := c.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
			Stream:   c.config.StreamKey,
			Group:    c.config.GroupName,
			Consumer: c.config.ConsumerName,
			MinIdle:  c.config.ClaimIdleTime,
			Start:    cursor,
			Count:    c.config.BatchSize,
		}).Result()
		if err != nil {
			return err
		}

		if len(messages) > 0 {
			c.logger.Info("reclaimed idle pending messages",
				"count", len(messages),
				"min_idle", c.config.ClaimIdleTime,
			)
			c.routeReclaimedMessages(ctx, messages)
		}

		if next == "0-0" {
			return nil
		}
		cursor = next
	}
}

// parseEvent converts a Redis Stream message to an Event.
func (c *Consumer) parseEvent(message redis.XMessage) Event {
	event := Event{
		MessageID: message.ID,
		Metadata:  make(map[string]string),
	}

	if v, ok := message.Values["event_id"].(string); ok {
		event.EventID = v
	}
	if v, ok := message.Values["event_type"].(string); ok {
		event.EventType = v
	}
	if v, ok := message.Values["source"].(string); ok {
		event.Source = v
	}
	if v, ok := message.Values["created_at"].(string); ok {
		parsed, parseErr := time.Parse(time.RFC3339, v)
		if parseErr != nil {
			c.logger.Warn("failed to parse event created_at",
				"message_id", message.ID,
				"created_at", v,
				"error", parseErr,
			)
		} else {
			event.CreatedAt = parsed
		}
	}
	if v, ok := message.Values["payload"].(string); ok {
		event.Payload = json.RawMessage(v)
	}
	if v, ok := message.Values["metadata"].(string); ok {
		if unmarshalErr := json.Unmarshal([]byte(v), &event.Metadata); unmarshalErr != nil {
			c.logger.Warn("failed to unmarshal event metadata",
				"message_id", message.ID,
				"error", unmarshalErr,
			)
		}
	}

	return event
}
