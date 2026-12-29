package source_use_usecase

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"alt/domain"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLister struct {
	mu    sync.Mutex
	pages [][]*domain.ScrapingDomain
	calls int
	err   error
	hook  func(call int)
}

func (f *fakeLister) List(_ context.Context, offset, limit int) ([]*domain.ScrapingDomain, error) {
	f.mu.Lock()
	f.calls++
	call := f.calls
	err := f.err
	hook := f.hook
	pages := f.pages
	f.mu.Unlock()

	if hook != nil {
		hook(call)
	}
	if err != nil {
		return nil, err
	}
	var all []*domain.ScrapingDomain
	for _, p := range pages {
		all = append(all, p...)
	}
	if offset >= len(all) {
		return []*domain.ScrapingDomain{}, nil
	}
	end := min(offset+limit, len(all))
	return all[offset:end], nil
}

func (f *fakeLister) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeLister) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func allowedDomain(host string, fetchedAt time.Time) *domain.ScrapingDomain {
	status := 200
	content := "User-agent: *\nAllow: /"
	return &domain.ScrapingDomain{
		Domain:              host,
		AIUse:               domain.AIUseFollowSite,
		RobotsTxtLastStatus: &status,
		RobotsTxtFetchedAt:  &fetchedAt,
		RobotsTxtContent:    &content,
	}
}

func blockedDomain(host string, fetchedAt time.Time) *domain.ScrapingDomain {
	status := 200
	content := "User-agent: ChatGPT-User\nDisallow: /"
	return &domain.ScrapingDomain{
		Domain:              host,
		AIUse:               domain.AIUseFollowSite,
		RobotsTxtLastStatus: &status,
		RobotsTxtFetchedAt:  &fetchedAt,
		RobotsTxtContent:    &content,
	}
}

func TestAIMaterialHosts_PagesFiltersLowercasesDeduplicatesAndSorts(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	items := make([]*domain.ScrapingDomain, 0, pageSize+3)
	items = append(items, allowedDomain("Zeta.Example.COM", now))
	items = append(items, blockedDomain("blocked.example.com", now))
	for i := 0; i < pageSize-2; i++ {
		items = append(items, blockedDomain("skip.example.com", now))
	}
	// Second page items
	items = append(items, allowedDomain("alpha.example.com", now))
	items = append(items, allowedDomain("ALPHA.EXAMPLE.COM", now))
	onReq := allowedDomain("onreq.example.com", now)
	onReq.AIUse = domain.AIUseOnRequest
	items = append(items, onReq)

	lister := &fakeLister{pages: [][]*domain.ScrapingDomain{items}}
	uc := NewSourceUseUsecase(lister, WithClock(func() time.Time { return now }))

	got, err := uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha.example.com", "zeta.example.com"}, got)
	assert.Equal(t, 2, lister.callCount())

	// Mutating returned slice must not corrupt cache.
	got[0] = "mutated.example.com"
	got2, err := uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha.example.com", "zeta.example.com"}, got2)
	assert.Equal(t, 2, lister.callCount(), "cache hit should not reload")
}

func TestAIMaterialHosts_CachesFor5MinutesThenReloads(t *testing.T) {
	cur := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	lister := &fakeLister{pages: [][]*domain.ScrapingDomain{{allowedDomain("a.example.com", cur)}}}
	uc := NewSourceUseUsecase(lister, WithClock(func() time.Time { return cur }))

	got, err := uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a.example.com"}, got)
	assert.Equal(t, 1, lister.callCount())

	cur = cur.Add(5 * time.Minute)
	got, err = uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a.example.com"}, got)
	assert.Equal(t, 1, lister.callCount())

	cur = cur.Add(time.Second)
	lister.pages = [][]*domain.ScrapingDomain{{allowedDomain("b.example.com", cur)}}
	got, err = uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"b.example.com"}, got)
	assert.Equal(t, 2, lister.callCount())
}

func TestAIMaterialHosts_ColdLoadErrorReturned(t *testing.T) {
	lister := &fakeLister{err: errors.New("db down")}
	uc := NewSourceUseUsecase(lister)

	got, err := uc.AIMaterialHosts(t.Context())
	require.Error(t, err)
	assert.Nil(t, got)
}

func TestAIMaterialHosts_StaleServedUpToOneHourWithWarnLog(t *testing.T) {
	cur := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	lister := &fakeLister{pages: [][]*domain.ScrapingDomain{{allowedDomain("a.example.com", cur)}}}
	uc := NewSourceUseUsecase(lister, WithClock(func() time.Time { return cur }), WithLogger(log))

	got, err := uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a.example.com"}, got)

	lister.setErr(errors.New("temporary outage"))
	cur = cur.Add(30 * time.Minute)
	got, err = uc.AIMaterialHosts(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []string{"a.example.com"}, got)
	assert.Contains(t, logBuf.String(), "level=WARN")

	cur = cur.Add(30*time.Minute + time.Second)
	got, err = uc.AIMaterialHosts(t.Context())
	require.Error(t, err)
	assert.Nil(t, got)
}

func TestAIMaterialHosts_SingleflightCoalescesConcurrentLoads(t *testing.T) {
	cur := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	var calls atomic.Int32
	lister := &fakeLister{
		pages: [][]*domain.ScrapingDomain{{allowedDomain("a.example.com", cur)}},
		hook: func(int) {
			if calls.Add(1) == 1 {
				started <- struct{}{}
				<-release
			}
		},
	}
	uc := NewSourceUseUsecase(lister, WithClock(func() time.Time { return cur }))

	const n = 5
	var wg sync.WaitGroup
	results := make([][]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = uc.AIMaterialHosts(t.Context())
		}(i)
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	assert.Equal(t, int32(1), calls.Load())
	for i := range n {
		require.NoError(t, errs[i])
		assert.Equal(t, []string{"a.example.com"}, results[i])
	}
}
