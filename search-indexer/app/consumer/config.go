// Package consumer provides Redis Streams consumer for search-indexer.
package consumer

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"search-indexer/config"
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
	// after exceeding MaxDeliveries. Should be separate from StreamKey so the
	// main consumer does not keep reprocessing dead letters.
	DLQStreamKey string
	// MaxDeliveries is the maximum number of times a single message may be
	// delivered before it is moved to the DLQ. Zero disables DLQ routing.
	// Malformed events move after maxMalformedDeliveries if that is lower.
	MaxDeliveries int64
	// ReaperInterval is how often the consumer scans the pending entries list
	// for messages that have exceeded MaxDeliveries.
	ReaperInterval time.Duration
	// DLQMaxLen caps the DLQ stream's length at XADD time. Zero or negative
	// falls back to defaultDLQMaxLen -- see effectiveDLQMaxLen.
	DLQMaxLen int64
}

// defaultDLQMaxLen bounds the DLQ stream when no cap is configured. Its own
// XADD is the DLQ's first line of defence: mq-hub's periodic XTRIM pass is the
// only other bound, and no service consumes a DLQ. redis-streams runs
// maxmemory 1gb under noeviction where XADD is denyoom, so an unbounded DLQ
// carrying whole original payloads eventually rejects every producer's publish
// (compose/mq.yaml records that self-locking condition). The value matches
// mq-hub's STREAM_MAX_LEN so the DLQ can never outgrow the live stream it
// shadows.
const defaultDLQMaxLen int64 = 10000

// effectiveDLQMaxLen resolves the cap actually handed to XADD. An unset cap
// resolves to the bounded default rather than to "unbounded": Config is also
// built as a struct literal (tests, future call sites), and an unbounded DLQ
// is precisely the failure mode this cap exists to prevent, so forgetting a
// field must not be able to reach it.
func (c Config) effectiveDLQMaxLen() int64 {
	if c.DLQMaxLen > 0 {
		return c.DLQMaxLen
	}
	return defaultDLQMaxLen
}

const (
	// The longest outage on record kept events pending for 50 hours.
	downstreamOutageBudget = 72 * time.Hour
	maxMalformedDeliveries = 5

	defaultReaperInterval = 60 * time.Second
)

// DefaultConfig returns a default consumer configuration.
func DefaultConfig() Config {
	return Config{
		RedisURL:       "redis://localhost:6379",
		GroupName:      "search-indexer-group",
		ConsumerName:   "search-indexer-1",
		StreamKey:      "alt:events:articles",
		BatchSize:      200,
		BlockTimeout:   5 * time.Second,
		ClaimIdleTime:  30 * time.Second,
		Enabled:        false,
		DLQStreamKey:   "alt:events:articles:dlq",
		MaxDeliveries:  int64(downstreamOutageBudget / defaultReaperInterval),
		ReaperInterval: defaultReaperInterval,
		DLQMaxLen:      defaultDLQMaxLen,
	}
}

// ConfigFromEnv loads consumer configuration from environment variables.
func ConfigFromEnv() (Config, error) {
	cfg := DefaultConfig()

	redisPassword, err := config.ResolveRedisPassword(nil)
	if err != nil {
		return cfg, fmt.Errorf("resolve redis password: %w", err)
	}
	cfg.RedisPassword = redisPassword

	if v := os.Getenv("REDIS_STREAMS_URL"); v != "" {
		cfg.RedisURL = v
	}
	if v := os.Getenv("CONSUMER_GROUP"); v != "" {
		cfg.GroupName = v
	}
	if v := os.Getenv("CONSUMER_NAME"); v != "" {
		cfg.ConsumerName = v
	}
	if v := os.Getenv("CONSUMER_STREAM_KEY"); v != "" {
		cfg.StreamKey = v
	}
	if v := os.Getenv("CONSUMER_BATCH_SIZE"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			cfg.BatchSize = n
		}
	}
	if v := os.Getenv("CONSUMER_ENABLED"); v != "" {
		cfg.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("CONSUMER_DLQ_STREAM"); v != "" {
		cfg.DLQStreamKey = v
	}
	if v := os.Getenv("CONSUMER_MAX_DELIVERIES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			cfg.MaxDeliveries = n
		}
	}
	if v := os.Getenv("CONSUMER_REAPER_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.ReaperInterval = d
		}
	}
	if v := os.Getenv("CONSUMER_DLQ_MAX_LEN"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			cfg.DLQMaxLen = n
		}
	}

	return cfg, nil
}
