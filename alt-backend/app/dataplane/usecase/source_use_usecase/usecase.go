package source_use_usecase

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"alt/domain"

	"golang.org/x/sync/singleflight"
)

const (
	DefaultCacheTTL = 5 * time.Minute
	DefaultMaxStale = time.Hour
	pageSize        = 200
	computeTimeout  = 30 * time.Second
)

type ScrapingDomainLister interface {
	List(ctx context.Context, offset, limit int) ([]*domain.ScrapingDomain, error)
}

type Option func(*SourceUseUsecase)

func WithClock(now func() time.Time) Option {
	return func(u *SourceUseUsecase) {
		if now != nil {
			u.now = now
		}
	}
}

func WithCacheTTL(ttl time.Duration) Option {
	return func(u *SourceUseUsecase) {
		if ttl > 0 {
			u.cacheTTL = ttl
		}
	}
}

func WithMaxStale(maxStale time.Duration) Option {
	return func(u *SourceUseUsecase) {
		if maxStale > 0 {
			u.maxStale = maxStale
		}
	}
}

func WithLogger(l *slog.Logger) Option {
	return func(u *SourceUseUsecase) {
		if l != nil {
			u.logger = l
		}
	}
}

type SourceUseUsecase struct {
	lister   ScrapingDomainLister
	now      func() time.Time
	cacheTTL time.Duration
	maxStale time.Duration
	logger   *slog.Logger

	mu          sync.Mutex
	cachedHosts []string
	cachedAt    time.Time
	hasLoaded   bool

	sf singleflight.Group
}

func NewSourceUseUsecase(lister ScrapingDomainLister, opts ...Option) *SourceUseUsecase {
	if lister == nil {
		panic("source_use_usecase: ScrapingDomainLister is required")
	}
	u := &SourceUseUsecase{
		lister:   lister,
		now:      time.Now,
		cacheTTL: DefaultCacheTTL,
		maxStale: DefaultMaxStale,
		logger:   slog.Default(),
	}
	for _, opt := range opts {
		opt(u)
	}
	return u
}

func (u *SourceUseUsecase) AIMaterialHosts(ctx context.Context) ([]string, error) {
	if hosts, ok := u.freshCached(); ok {
		return hosts, nil
	}

	val, err, _ := u.sf.Do("ai_material_hosts", func() (any, error) {
		if hosts, ok := u.freshCached(); ok {
			return hosts, nil
		}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), computeTimeout)
		defer cancel()

		hosts, loadErr := u.load(cctx)
		if loadErr != nil {
			if stale, ok := u.staleCached(); ok {
				u.logger.WarnContext(cctx, "failed to reload ai material hosts; serving stale cache",
					"error", loadErr, "age", u.now().Sub(u.cachedTimestamp()).String())
				return stale, nil
			}
			return nil, loadErr
		}
		u.store(hosts)
		return hosts, nil
	})
	if err != nil {
		return nil, err
	}
	return slices.Clone(val.([]string)), nil
}

func (u *SourceUseUsecase) load(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})
	offset := 0

	for {
		page, err := u.lister.List(ctx, offset, pageSize)
		if err != nil {
			return nil, err
		}
		for _, sd := range page {
			if !sd.AcceptsAutomaticAI() {
				continue
			}
			host := strings.ToLower(strings.TrimSpace(sd.Domain))
			if host != "" {
				seen[host] = struct{}{}
			}
		}
		if len(page) < pageSize {
			break
		}
		offset += len(page)
	}

	hosts := make([]string, 0, len(seen))
	for host := range seen {
		hosts = append(hosts, host)
	}
	slices.Sort(hosts)
	return hosts, nil
}

func (u *SourceUseUsecase) freshCached() ([]string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.hasLoaded || u.now().Sub(u.cachedAt) > u.cacheTTL {
		return nil, false
	}
	return slices.Clone(u.cachedHosts), true
}

func (u *SourceUseUsecase) staleCached() ([]string, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.hasLoaded || u.now().Sub(u.cachedAt) > u.maxStale {
		return nil, false
	}
	return slices.Clone(u.cachedHosts), true
}

func (u *SourceUseUsecase) cachedTimestamp() time.Time {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cachedAt
}

func (u *SourceUseUsecase) store(hosts []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.cachedHosts = slices.Clone(hosts)
	u.cachedAt = u.now()
	u.hasLoaded = true
}
