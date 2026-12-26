package redis_slot_store

import (
	"context"
	"fmt"
	"time"
)

// SetHold implements rate_limiter.HoldStore; the latest answer replaces an earlier hold.
func (s *Store) SetHold(ctx context.Context, key, owner string, ttl time.Duration) error {
	if err := s.client.Set(ctx, KeyPrefix+key, owner, ttl).Err(); err != nil {
		return fmt.Errorf("set hold %q: %w", KeyPrefix+key, err)
	}
	return nil
}

// HoldRemaining implements rate_limiter.HoldStore with PTTL, since the limiter's Redis user may not GET.
func (s *Store) HoldRemaining(ctx context.Context, key string) (time.Duration, error) {
	remaining, err := s.client.PTTL(ctx, KeyPrefix+key).Result()
	if err != nil {
		return 0, fmt.Errorf("read hold %q: %w", KeyPrefix+key, err)
	}
	return max(0, remaining), nil
}
