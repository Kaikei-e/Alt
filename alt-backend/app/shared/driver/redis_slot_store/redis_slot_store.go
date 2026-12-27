// Package redis_slot_store is the Redis-backed arbiter behind
// utils/rate_limiter's cross-process per-host interval.
//
// It exists because ADR-000954 put two internet-facing binaries in one
// deployment (cmd/backend fetches synchronously for the user, cmd/harvester
// fetches on a schedule), and a token bucket in one process cannot see the
// other's requests. CLAUDE.md rule 2 is a promise to the remote host, so the
// arbiter has to sit outside both processes.
//
// The whole protocol is two Redis commands. A slot is a key that exists for
// one interval:
//
//	SET  <prefix><namespace>:<host> <owner> PX <interval> NX   -> won the slot
//	PTTL <prefix><namespace>:<host>                            -> how long to wait
//
// There is no release. Slots expire, which is what makes a process that dies
// mid-fetch harmless: its slot lapses on its own, and until it does the host
// is protected exactly as if the process were still working (its request may
// well have arrived).
package redis_slot_store

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"alt/utils/rate_limiter"

	"github.com/redis/go-redis/v9"
)

// KeyPrefix namespaces every slot key. The production instance is
// redis-streams, which also carries mq-hub's event streams; the prefix keeps
// the two sets of keys legible to an operator running KEYS or SCAN.
const KeyPrefix = "host_rate_limiter:v1:"

const (
	// dialTimeout / opTimeout keep a wedged or overloaded Redis from turning
	// into a fetch that hangs. A slot decision is worth a few milliseconds, not
	// a stalled scheduler tick — past these, the caller degrades to its local
	// interval and says so. A reader waits two seconds at most for the whole
	// decision, so nothing here is retried either.
	dialTimeout = 300 * time.Millisecond
	opTimeout   = 300 * time.Millisecond
)

// go-redis passes PTTL's sentinel replies through without scaling them to milliseconds.
const (
	pttlNoExpiry time.Duration = -1
	pttlKeyGone  time.Duration = -2
)

// Store implements rate_limiter.SlotStore against Redis.
type Store struct {
	client redis.UniversalClient
}

// New wraps an already-configured client. Used by the tests (miniredis) and by
// any caller that wants to share a connection pool.
func New(client redis.UniversalClient) *Store {
	return &Store{client: client}
}

// NewFromURL builds a Store from a redis:// URL and an authentication
// password ("" when the target has no requirepass).
//
// An empty URL is an error rather than a Store that quietly does nothing:
// "coordination is off" is a decision the composition root makes explicitly
// (HOST_RATE_LIMITER_REDIS_URL unset -> rate_limiter.ModeLocal, logged at
// startup), and it must never be something this constructor infers
// (CLAUDE.md rules 8 and 9).
func NewFromURL(rawURL, password string) (*Store, error) {
	if rawURL == "" {
		return nil, fmt.Errorf("redis slot store: empty URL; the caller must decide between distributed and local mode, not this constructor")
	}

	opt, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("redis slot store: parse url: %w", err)
	}

	if password != "" {
		opt.Password = password
	}

	opt.DialTimeout = dialTimeout
	opt.ReadTimeout = opTimeout
	opt.WriteTimeout = opTimeout
	opt.PoolTimeout = opTimeout
	opt.MaxRetries = -1
	opt.DialerRetries = 1
	// One slot decision per fetch is a trickle; a large pool would only hold
	// idle connections open on a box that runs everything on one host.
	if opt.PoolSize == 0 {
		opt.PoolSize = 4
	}

	return New(redis.NewClient(opt)), nil
}

// AcquireSlot implements rate_limiter.SlotStore.
func (s *Store) AcquireSlot(ctx context.Context, key, owner string, ttl time.Duration) (bool, time.Duration, error) {
	fullKey := KeyPrefix + key

	acquired, err := s.client.SetNX(ctx, fullKey, owner, ttl).Result()
	if err != nil {
		return false, 0, fmt.Errorf("acquire slot %q: %w", fullKey, err)
	}
	if acquired {
		return true, 0, nil
	}

	remaining, err := s.client.PTTL(ctx, fullKey).Result()
	if err != nil {
		// The slot is somebody else's; we simply could not read how long is
		// left. Report no hint rather than an error — the caller already knows
		// it has to wait, and a full interval is its safe default.
		slog.WarnContext(ctx, "redis_slot_store: PTTL failed, omitting retry hint", "key", fullKey, "error", err)
		return false, rate_limiter.RetryAfterUnknown, nil //nolint:nilerr // PTTL failure only omits retry hint; caller falls back to full interval
	}

	switch remaining {
	case pttlKeyGone:
		return false, 0, nil
	case pttlNoExpiry:
		return false, rate_limiter.RetryAfterUnknown, nil
	default:
		return false, remaining, nil
	}
}

// Close releases the connection pool.
func (s *Store) Close() error {
	if closer, ok := s.client.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			return fmt.Errorf("close redis slot store: %w", err)
		}
	}
	return nil
}

// Ping reports whether the arbiter is reachable. The composition roots call it
// once at startup so the mode log states what is actually true, instead of
// stating the configured intent and leaving the first degraded warning to
// arrive minutes later.
func (s *Store) Ping(ctx context.Context) error {
	if err := s.client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping redis slot store: %w", err)
	}
	return nil
}
