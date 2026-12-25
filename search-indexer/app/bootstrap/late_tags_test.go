package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"search-indexer/config"
	"search-indexer/domain"
	"search-indexer/port"
	"search-indexer/usecase"
)

type catalogRow struct {
	id        string
	tags      []string
	createdAt time.Time
}

func (r *catalogRow) article() *domain.Article {
	a, err := domain.NewArticle(r.id, "Title "+r.id, "Body", r.tags, r.createdAt, "user-1")
	if err != nil {
		panic(err)
	}
	return a
}

func (r *catalogRow) compare(at time.Time, id string) int {
	return cmp.Or(r.createdAt.Compare(at), cmp.Compare(r.id, id))
}

// articleCatalog stands in for alt-data-hub: tags can change after an article was listed.
type articleCatalog struct {
	mu   sync.Mutex
	rows []*catalogRow
}

func (c *articleCatalog) add(id string, createdAt time.Time, tags ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows = append(c.rows, &catalogRow{id: id, tags: tags, createdAt: createdAt})
	slices.SortFunc(c.rows, func(a, b *catalogRow) int { return a.compare(b.createdAt, b.id) })
}

func (c *articleCatalog) tag(id string, tags ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.rows {
		if r.id == id {
			r.tags = tags
		}
	}
}

func catalogPage(rows []*catalogRow, limit int) ([]*domain.Article, *time.Time, string, error) {
	rows = rows[:min(len(rows), limit)]
	if len(rows) == 0 {
		return nil, nil, "", nil
	}
	articles := make([]*domain.Article, 0, len(rows))
	for _, r := range rows {
		articles = append(articles, r.article())
	}
	last := rows[len(rows)-1]
	return articles, &last.createdAt, last.id, nil
}

func (c *articleCatalog) GetArticlesWithTags(_ context.Context, lastCreatedAt *time.Time, lastID string, limit int) ([]*domain.Article, *time.Time, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var older []*catalogRow
	for _, r := range slices.Backward(c.rows) {
		if lastCreatedAt == nil || r.compare(*lastCreatedAt, lastID) < 0 {
			older = append(older, r)
		}
	}
	return catalogPage(older, limit)
}

func (c *articleCatalog) GetArticlesWithTagsForward(_ context.Context, mark *time.Time, lastCreatedAt *time.Time, lastID string, limit int) ([]*domain.Article, *time.Time, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var newer []*catalogRow
	for _, r := range c.rows {
		if r.createdAt.After(*mark) && (lastCreatedAt == nil || r.compare(*lastCreatedAt, lastID) > 0) {
			newer = append(newer, r)
		}
	}
	return catalogPage(newer, limit)
}

func (c *articleCatalog) GetDeletedArticles(context.Context, *time.Time, int) ([]string, *time.Time, error) {
	return nil, nil, nil
}

func (c *articleCatalog) GetLatestCreatedAt(context.Context) (*time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.rows) == 0 {
		return nil, nil
	}
	return &c.rows[len(c.rows)-1].createdAt, nil
}

func (c *articleCatalog) GetArticleByID(_ context.Context, id string) (*domain.Article, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, r := range c.rows {
		if r.id == id {
			return r.article(), nil
		}
	}
	return nil, domain.ErrArticleNotFound
}

// memoryIndex is a search index that lists documents in arrival order and counts what it is sent.
type memoryIndex struct {
	noopSearchEngine

	mu            sync.Mutex
	order         []string
	docs          map[string]domain.SearchDocument
	sent          map[string]int
	sentTotal     int
	listingBroken bool
}

func newMemoryIndex() *memoryIndex {
	return &memoryIndex{docs: map[string]domain.SearchDocument{}, sent: map[string]int{}}
}

func (m *memoryIndex) IndexDocuments(_ context.Context, docs []domain.SearchDocument) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range docs {
		if _, ok := m.docs[d.ID]; !ok {
			m.order = append(m.order, d.ID)
		}
		m.docs[d.ID] = d
		m.sent[d.ID]++
		m.sentTotal++
	}
	return nil
}

func (m *memoryIndex) ListUntaggedDocumentIDs(_ context.Context, offset, limit int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listingBroken {
		return nil, errors.New("index unavailable")
	}
	var ids []string
	for _, id := range m.order {
		if len(m.docs[id].Tags) == 0 {
			ids = append(ids, id)
		}
	}
	ids = ids[min(offset, len(ids)):]
	return ids[:min(limit, len(ids))], nil
}

func (m *memoryIndex) searchByTag(tag string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for _, id := range m.order {
		if slices.Contains(m.docs[id].Tags, tag) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *memoryIndex) holds(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.docs[id]
	return ok
}

func (m *memoryIndex) sentCount(id string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sent[id]
}

func (m *memoryIndex) total() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sentTotal
}

func (m *memoryIndex) breakListing(broken bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listingBroken = broken
}

var (
	_ port.ArticleRepository = (*articleCatalog)(nil)
	_ port.SearchEngine      = (*memoryIndex)(nil)
)

// startIndexLoop runs the loop on the fake clock; nextCycle lets exactly one polling cycle pass.
func startIndexLoop(t *testing.T, catalog *articleCatalog, index *memoryIndex) (nextCycle func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runIndexLoop(ctx, usecase.NewIndexArticlesUsecase(catalog, index, nil))
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	synctest.Wait()
	return func() {
		time.Sleep(config.IndexInterval)
		synctest.Wait()
	}
}

func setBatchSize(t *testing.T, n int) {
	t.Helper()
	prev := config.IndexBatchSize
	config.IndexBatchSize = n
	t.Cleanup(func() { config.IndexBatchSize = prev })
}

func assertFoundByTag(t *testing.T, index *memoryIndex, tag string, want ...string) {
	t.Helper()
	if got := index.searchByTag(tag); !slices.Equal(got, want) {
		t.Fatalf("articles found by tag %q = %v, want %v", tag, got, want)
	}
}

func TestRunIndexLoop_LateTag_ArticleIndexedByBackfill(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		catalog.add("late", time.Now().Add(-time.Minute))
		nextCycle := startIndexLoop(t, catalog, index)
		if !index.holds("late") {
			t.Fatal("setup: the article must be indexed before it is tagged")
		}

		catalog.tag("late", "solar")
		nextCycle()

		assertFoundByTag(t, index, "solar", "late")
	})
}

func TestRunIndexLoop_LateTag_ArticleIndexedByIncrementalPhase(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		catalog.add("seed", time.Now().Add(-time.Hour), "seeded")
		nextCycle := startIndexLoop(t, catalog, index)
		catalog.add("late", time.Now())
		nextCycle()
		if !index.holds("late") {
			t.Fatal("setup: the article must be indexed before it is tagged")
		}

		catalog.tag("late", "solar")
		nextCycle()

		assertFoundByTag(t, index, "solar", "late")
	})
}

func TestRunIndexLoop_LateTag_ArrivesAfterAMonth(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		catalog.add("late", time.Now().Add(-time.Minute))
		nextCycle := startIndexLoop(t, catalog, index)
		time.Sleep(30 * 24 * time.Hour)
		synctest.Wait()

		catalog.tag("late", "solar")
		nextCycle()

		assertFoundByTag(t, index, "solar", "late")
	})
}

func TestRunIndexLoop_ArticleTaggedBeforeIndexingIsFoundByTag(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		catalog.add("early", time.Now().Add(-time.Minute), "solar")
		startIndexLoop(t, catalog, index)

		assertFoundByTag(t, index, "solar", "early")
	})
}

func TestRunIndexLoop_SendsArticlesAgainOnlyWhenTagsArrive(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		start := time.Now()
		catalog.add("tagged", start.Add(-3*time.Minute), "solar")
		catalog.add("never-tagged", start.Add(-2*time.Minute))
		catalog.add("late", start.Add(-time.Minute))
		nextCycle := startIndexLoop(t, catalog, index)
		nextCycle()
		catalog.tag("late", "solar")
		for range 20 {
			nextCycle()
		}

		for id, want := range map[string]int{"tagged": 1, "never-tagged": 1, "late": 2} {
			if got := index.sentCount(id); got != want {
				t.Errorf("%s was sent %d times over 21 cycles, want %d", id, got, want)
			}
		}
	})
}

func TestRunIndexLoop_LateTagWritesAreBoundedPerCycle(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	setBatchSize(t, 5)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		start := time.Now()
		const articles = 12
		for i := range articles {
			catalog.add(fmt.Sprintf("a%02d", i), start.Add(-time.Duration(i+1)*time.Minute))
		}
		nextCycle := startIndexLoop(t, catalog, index)
		for i := range articles {
			catalog.tag(fmt.Sprintf("a%02d", i), "solar")
		}

		var perCycle []int
		for range 5 {
			before := index.total()
			nextCycle()
			perCycle = append(perCycle, index.total()-before)
		}

		if slices.Max(perCycle) > 5 {
			t.Errorf("documents sent per cycle = %v, want at most 5", perCycle)
		}
		if got := len(index.searchByTag("solar")); got != articles {
			t.Errorf("articles found by tag = %d, want %d (sent per cycle %v)", got, articles, perCycle)
		}
	})
}

func TestRunIndexLoop_UntaggableArticlesDoNotStarveNewerOnes(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	setBatchSize(t, 2)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		start := time.Now()
		for i := range 5 {
			catalog.add(fmt.Sprintf("never-%d", i), start.Add(-time.Duration(i+1)*time.Minute))
		}
		nextCycle := startIndexLoop(t, catalog, index)
		catalog.add("late", time.Now())
		nextCycle()
		catalog.tag("late", "solar")

		// Six untagged documents at two per cycle: three cycles, plus one that starts over.
		for range 4 {
			nextCycle()
		}

		assertFoundByTag(t, index, "solar", "late")
	})
}

func TestRunIndexLoop_LateTagFailureDoesNotHoldUpNewArticles(t *testing.T) {
	captureLogs(t, slog.LevelInfo)
	synctest.Test(t, func(t *testing.T) {
		catalog, index := &articleCatalog{}, newMemoryIndex()
		catalog.add("late", time.Now().Add(-time.Minute))
		nextCycle := startIndexLoop(t, catalog, index)
		index.breakListing(true)
		catalog.tag("late", "solar")
		catalog.add("new", time.Now(), "wind")
		for range 3 {
			nextCycle()
		}
		if got := index.sentCount("new"); got != 1 {
			t.Errorf("new article was sent %d times while the lookup failed, want 1", got)
		}

		index.breakListing(false)
		nextCycle()

		assertFoundByTag(t, index, "solar", "late")
	})
}
