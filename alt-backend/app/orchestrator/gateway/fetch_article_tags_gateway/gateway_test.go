package fetch_article_tags_gateway

import (
	"alt/domain"
	"alt/orchestrator/port/article_tags_quota_port"
	"alt/shared/driver/mqhub_connect"
	"alt/utils/logger"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestMain(m *testing.M) {
	logger.InitLogger()
	os.Exit(m.Run())
}

// --- stubs ---

type stubDB struct {
	fetchTagsResult []*domain.FeedTag
	fetchTagsErr    error
	fetchArticle    *domain.ArticleContent
	fetchArticleErr error
	upsertCalled    bool
	upsertArticleID string
	upsertFeedID    string
	upsertTags      []domain.TagUpsert
	upsertResult    int32
	upsertErr       error
}

func (s *stubDB) FetchArticleTags(_ context.Context, _ string) ([]*domain.FeedTag, error) {
	return s.fetchTagsResult, s.fetchTagsErr
}

func withDefaultTestURL(a *domain.ArticleContent) *domain.ArticleContent {
	if a == nil || a.URL != "" {
		return a
	}
	cp := *a
	cp.URL = "https://example.com/1"
	return &cp
}

func newTestTagsGateway(db tagStore, article articleReader, tagger tagGenerator, config Config, quota article_tags_quota_port.ArticleTagsQuotaPort) *FetchArticleTagsGateway {
	return NewFetchArticleTagsGatewayWithPolicy(db, article, tagger, config, quota, &stubDomainPolicy{sd: autoAIAllowedDomain()})
}

func (s *stubDB) FetchArticleByID(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return withDefaultTestURL(s.fetchArticle), s.fetchArticleErr
}

func (s *stubDB) UpsertArticleTags(_ context.Context, articleID, feedID string, tags []domain.TagUpsert) (int32, error) {
	s.upsertCalled = true
	s.upsertArticleID = articleID
	s.upsertFeedID = feedID
	s.upsertTags = tags
	return s.upsertResult, s.upsertErr
}

type stubTagger struct {
	enabled      bool
	responses    []*mqhub_connect.GenerateTagsResponse
	errors       []error
	callCount    int
	lastRequests []mqhub_connect.GenerateTagsRequest
}

func (s *stubTagger) IsEnabled() bool {
	return s.enabled
}

func (s *stubTagger) GenerateTagsForArticle(_ context.Context, req mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	idx := s.callCount
	s.callCount++
	s.lastRequests = append(s.lastRequests, req)
	if idx < len(s.errors) && s.errors[idx] != nil {
		return nil, s.errors[idx]
	}
	if idx < len(s.responses) {
		return s.responses[idx], nil
	}
	return &mqhub_connect.GenerateTagsResponse{Success: false, ErrorMessage: "no response configured"}, nil
}

// --- tests ---

func TestFetchArticleTags_ExistingTags_ReturnsCached(t *testing.T) {
	now := time.Now()
	existingTags := []*domain.FeedTag{
		{ID: "tag-1", TagName: "golang", CreatedAt: now},
		{ID: "tag-2", TagName: "testing", CreatedAt: now},
	}

	db := &stubDB{fetchTagsResult: existingTags}
	tagger := &stubTagger{enabled: true}
	gw := newTestTagsGateway(db, db, tagger, DefaultConfig(), allowAllQuota{})

	tags, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(tags) != 2 {
		t.Fatalf("expected 2 tags, got %d", len(tags))
	}
	if tags[0].TagName != "golang" {
		t.Errorf("expected tag 'golang', got %q", tags[0].TagName)
	}
	// Tag generator should NOT be called
	if tagger.callCount != 0 {
		t.Errorf("expected tagger not to be called, got %d calls", tagger.callCount)
	}
}

func TestFetchArticleTags_NoTags_GeneratesAndPersists(t *testing.T) {
	article := &domain.ArticleContent{
		ID:      "article-1",
		Title:   "Test Article",
		Content: "Some content",
		URL:     "https://example.com/1",
		FeedID:  "feed-123",
	}

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{},
		fetchArticle:    article,
		upsertResult:    2,
	}

	tagger := &stubTagger{
		enabled: true,
		responses: []*mqhub_connect.GenerateTagsResponse{
			{
				Success:   true,
				ArticleID: "article-1",
				Tags: []mqhub_connect.GeneratedTag{
					{ID: "t1", Name: "tech", Confidence: 0.95},
					{ID: "t2", Name: "ai", Confidence: 0.85},
				},
				InferenceMs: 120.5,
			},
		},
	}

	gw := newTestTagsGateway(db, db, tagger, DefaultConfig(), allowAllQuota{})

	tags, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should return generated tags
	if len(tags) != 2 {
		t.Fatalf("expected 2 tags, got %d", len(tags))
	}
	if tags[0].TagName != "tech" {
		t.Errorf("expected tag 'tech', got %q", tags[0].TagName)
	}
	if tags[1].TagName != "ai" {
		t.Errorf("expected tag 'ai', got %q", tags[1].TagName)
	}

	// Should persist tags
	if !db.upsertCalled {
		t.Fatal("expected UpsertArticleTags to be called")
	}
	if db.upsertArticleID != "article-1" {
		t.Errorf("expected articleID 'article-1', got %q", db.upsertArticleID)
	}
	if db.upsertFeedID != "feed-123" {
		t.Errorf("expected feedID 'feed-123', got %q", db.upsertFeedID)
	}
	if len(db.upsertTags) != 2 {
		t.Fatalf("expected 2 upsert tags, got %d", len(db.upsertTags))
	}

	// Should pass FeedID in request
	if tagger.lastRequests[0].FeedID != "feed-123" {
		t.Errorf("expected FeedID 'feed-123' in request, got %q", tagger.lastRequests[0].FeedID)
	}
}

func TestFetchArticleTags_GenerateFails_RetriesOnce(t *testing.T) {
	article := &domain.ArticleContent{
		ID:      "article-1",
		Title:   "Test",
		Content: "Content",
		FeedID:  "feed-1",
	}

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{},
		fetchArticle:    article,
	}

	tagger := &stubTagger{
		enabled: true,
		errors:  []error{errors.New("network error"), nil},
		responses: []*mqhub_connect.GenerateTagsResponse{
			nil, // first call fails
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "retry-tag", Confidence: 0.9}},
			},
		},
	}

	cfg := DefaultConfig()
	cfg.RetryBackoff = time.Millisecond // fast for testing
	gw := newTestTagsGateway(db, db, tagger, cfg, allowAllQuota{})

	tags, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should succeed on retry
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}
	if tags[0].TagName != "retry-tag" {
		t.Errorf("expected tag 'retry-tag', got %q", tags[0].TagName)
	}

	// Should have made 2 attempts
	if tagger.callCount != 2 {
		t.Errorf("expected 2 tagger calls, got %d", tagger.callCount)
	}
}

func TestFetchArticleTags_UpsertFails_StillReturnsTags(t *testing.T) {
	article := &domain.ArticleContent{
		ID:     "article-1",
		Title:  "Test",
		FeedID: "feed-1",
	}

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{},
		fetchArticle:    article,
		upsertErr:       errors.New("db write error"),
	}

	tagger := &stubTagger{
		enabled: true,
		responses: []*mqhub_connect.GenerateTagsResponse{
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "persisted-fail", Confidence: 0.8}},
			},
		},
	}

	gw := newTestTagsGateway(db, db, tagger, DefaultConfig(), allowAllQuota{})

	tags, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should still return tags despite upsert failure
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}
	if tags[0].TagName != "persisted-fail" {
		t.Errorf("expected tag 'persisted-fail', got %q", tags[0].TagName)
	}

	// Upsert should have been attempted
	if !db.upsertCalled {
		t.Fatal("expected UpsertArticleTags to be called even though it fails")
	}
}

func TestFetchArticleTags_EmptyFeedID_SkipsUpsert(t *testing.T) {
	article := &domain.ArticleContent{
		ID:     "article-1",
		Title:  "No Feed",
		FeedID: "", // empty
	}

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{},
		fetchArticle:    article,
	}

	tagger := &stubTagger{
		enabled: true,
		responses: []*mqhub_connect.GenerateTagsResponse{
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "no-persist", Confidence: 0.7}},
			},
		},
	}

	gw := newTestTagsGateway(db, db, tagger, DefaultConfig(), allowAllQuota{})

	tags, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should return tags
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}

	// Should NOT call upsert
	if db.upsertCalled {
		t.Error("expected UpsertArticleTags NOT to be called for empty FeedID")
	}
}

func TestFetchArticleTags_AllRetriesFail_ReturnsTheFailure(t *testing.T) {
	article := &domain.ArticleContent{
		ID:     "article-1",
		Title:  "Test",
		FeedID: "feed-1",
	}

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{},
		fetchArticle:    article,
	}

	tagger := &stubTagger{
		enabled: true,
		errors:  []error{errors.New("fail-1"), errors.New("fail-2")},
	}

	cfg := DefaultConfig()
	cfg.RetryBackoff = time.Millisecond
	gw := newTestTagsGateway(db, db, tagger, cfg, allowAllQuota{})

	_, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err == nil || !strings.Contains(err.Error(), "fail-2") {
		t.Errorf("expected the last attempt's failure, got %v", err)
	}

	// Should have exhausted retries
	if tagger.callCount != 2 {
		t.Errorf("expected 2 attempts, got %d", tagger.callCount)
	}
}

func TestFetchArticleTags_FailureIsNotAnArticleWithoutTags(t *testing.T) {
	article := &domain.ArticleContent{ID: "article-1", Title: "Test", FeedID: "feed-1"}
	readFailed := errors.New("article store unavailable")

	for name, tc := range map[string]struct {
		db      *stubDB
		tagger  *stubTagger
		wantErr error
		wantMsg string
	}{
		"the article cannot be read": {
			db:      &stubDB{fetchArticleErr: readFailed},
			tagger:  successfulTagger(),
			wantErr: readFailed,
		},
		"the article does not exist": {
			db:      &stubDB{},
			tagger:  successfulTagger(),
			wantErr: domain.ErrArticleNotFound,
		},
		"the generator reports a failure": {
			db: &stubDB{fetchArticle: article},
			tagger: &stubTagger{enabled: true, responses: []*mqhub_connect.GenerateTagsResponse{
				{Success: false, ErrorMessage: "model not loaded"},
			}},
			wantMsg: "model not loaded",
		},
	} {
		t.Run(name, func(t *testing.T) {
			gw := newTestTagsGateway(tc.db, tc.db, tc.tagger, DefaultConfig(), allowAllQuota{})

			tags, err := gw.FetchArticleTags(context.Background(), "article-1")

			if err == nil {
				t.Fatalf("a failure came back as %d tags and no error", len(tags))
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("err = %v, want it to carry %q", err, tc.wantMsg)
			}
		})
	}
}

func TestFetchArticleTags_NoCandidatesIsAnEmptySuccess(t *testing.T) {
	db := &stubDB{fetchArticle: &domain.ArticleContent{ID: "article-1", FeedID: "feed-1"}}
	tagger := &stubTagger{enabled: true, responses: []*mqhub_connect.GenerateTagsResponse{{Success: true}}}
	gw := newTestTagsGateway(db, db, tagger, DefaultConfig(), allowAllQuota{})

	tags, err := gw.FetchArticleTags(context.Background(), "article-1")
	if err != nil {
		t.Fatalf("an article the generator found no tags for is not a failure: %v", err)
	}
	if len(tags) != 0 {
		t.Errorf("expected 0 tags, got %d", len(tags))
	}
}

// --- concurrent singleflight test ---

// concurrentTagger is a thread-safe tagger stub that tracks call count atomically
// and adds a small delay to simulate real tag generation latency.
type concurrentTagger struct {
	enabled   bool
	callCount atomic.Int32
	delay     time.Duration
	response  *mqhub_connect.GenerateTagsResponse
}

func (s *concurrentTagger) IsEnabled() bool { return s.enabled }

func (s *concurrentTagger) GenerateTagsForArticle(_ context.Context, _ mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	s.callCount.Add(1)
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return s.response, nil
}

func TestFetchArticleTags_ConcurrentSameArticle_SingleGeneration(t *testing.T) {
	article := &domain.ArticleContent{
		ID:      "article-concurrent",
		Title:   "Concurrent Test",
		Content: "Content for concurrent test",
		FeedID:  "feed-concurrent",
	}

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{}, // no existing tags → triggers on-the-fly
		fetchArticle:    article,
		upsertResult:    1,
	}

	tagger := &concurrentTagger{
		enabled: true,
		delay:   50 * time.Millisecond, // simulate generation latency
		response: &mqhub_connect.GenerateTagsResponse{
			Success:   true,
			ArticleID: "article-concurrent",
			Tags: []mqhub_connect.GeneratedTag{
				{ID: "t1", Name: "concurrent-tag", Confidence: 0.9},
			},
			InferenceMs: 50,
		},
	}

	cfg := DefaultConfig()
	cfg.MaxRetries = 0 // no retries for this test
	gw := newTestTagsGateway(db, db, tagger, cfg, allowAllQuota{})

	const goroutines = 10
	var wg sync.WaitGroup
	wg.Add(goroutines)

	results := make([][]*domain.FeedTag, goroutines)
	errs := make([]error, goroutines)

	for i := 0; i < goroutines; i++ {
		go func(idx int) {
			defer wg.Done()
			tags, err := gw.FetchArticleTags(context.Background(), "article-concurrent")
			results[idx] = tags
			errs[idx] = err
		}(i)
	}

	wg.Wait()

	// All goroutines should succeed
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d returned error: %v", i, err)
		}
	}

	// All goroutines should get the same tags
	for i, tags := range results {
		if len(tags) != 1 {
			t.Fatalf("goroutine %d: expected 1 tag, got %d", i, len(tags))
		}
		if tags[0].TagName != "concurrent-tag" {
			t.Errorf("goroutine %d: expected tag 'concurrent-tag', got %q", i, tags[0].TagName)
		}
	}

	// Critical assertion: GenerateTagsForArticle should be called only ONCE
	// thanks to singleflight deduplication.
	calls := int(tagger.callCount.Load())
	if calls != 1 {
		t.Errorf("expected GenerateTagsForArticle to be called exactly 1 time, got %d", calls)
	}
}

type userScopedArticleReader struct {
	ownerID uuid.UUID
	article *domain.ArticleContent
}

func (r *userScopedArticleReader) FetchArticleByID(ctx context.Context, _ string) (*domain.ArticleContent, error) {
	u, err := domain.GetUserFromContext(ctx)
	if err != nil || u.UserID != r.ownerID {
		return nil, nil //nolint:nilerr // stub returns (nil, nil) when caller lacks matching user context
	}
	return withDefaultTestURL(r.article), nil
}

type blockingTagger struct {
	entered  chan struct{}
	release  chan struct{}
	once     sync.Once
	response *mqhub_connect.GenerateTagsResponse
}

func (t *blockingTagger) IsEnabled() bool { return true }

func (t *blockingTagger) GenerateTagsForArticle(_ context.Context, _ mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	t.once.Do(func() { close(t.entered) })
	<-t.release
	return t.response, nil
}

func TestFetchArticleTags_ConcurrentCrossUser_DoesNotShareSingleflightResult(t *testing.T) {
	userA := uuid.MustParse("11111111-1111-4111-8111-111111111111")
	userB := uuid.MustParse("99999999-9999-4999-8999-999999999999")
	articleID := "article-owned-by-a"

	ctxA := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID: userA, Email: "a@example.com", Role: domain.UserRoleUser, TenantID: userA, ExpiresAt: time.Now().Add(time.Hour),
	})
	ctxB := domain.SetUserContext(context.Background(), &domain.UserContext{
		UserID: userB, Email: "b@example.com", Role: domain.UserRoleUser, TenantID: userB, ExpiresAt: time.Now().Add(time.Hour),
	})

	db := &stubDB{
		fetchTagsResult: []*domain.FeedTag{},
		upsertResult:    1,
	}
	reader := &userScopedArticleReader{
		ownerID: userA,
		article: &domain.ArticleContent{
			ID:      articleID,
			Title:   "Private Article",
			Content: "Private Content",
			FeedID:  "feed-a",
		},
	}
	tagger := &blockingTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		response: &mqhub_connect.GenerateTagsResponse{
			Success:   true,
			ArticleID: articleID,
			Tags: []mqhub_connect.GeneratedTag{
				{ID: "t1", Name: "owner-secret-tag", Confidence: 0.95},
			},
		},
	}

	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, reader, tagger, cfg, allowAllQuota{})

	var (
		tagsA, tagsB []*domain.FeedTag
		errA, errB   error
		wg           sync.WaitGroup
	)
	wg.Add(2)

	go func() {
		defer wg.Done()
		tagsA, errA = gw.FetchArticleTags(ctxA, articleID)
	}()

	<-tagger.entered

	go func() {
		defer wg.Done()
		tagsB, errB = gw.FetchArticleTags(ctxB, articleID)
	}()

	time.Sleep(20 * time.Millisecond)
	close(tagger.release)
	wg.Wait()

	if errA != nil {
		t.Fatalf("userA error: %v", errA)
	}
	if !errors.Is(errB, domain.ErrArticleNotFound) {
		t.Fatalf("userB error = %v, want %v for userA's article", errB, domain.ErrArticleNotFound)
	}
	if len(tagsA) != 1 || tagsA[0].TagName != "owner-secret-tag" {
		t.Fatalf("expected userA to receive generated tag, got %+v", tagsA)
	}
	if len(tagsB) != 0 {
		t.Fatalf("expected userB to receive 0 tags for userA's article, got %+v", tagsB)
	}
}

func TestMapGeneratedTagsToDomain(t *testing.T) {
	now := time.Now()
	items := []mqhub_connect.GeneratedTag{
		{ID: "t1", Name: "tag1", Confidence: 0.95},
	}
	tags := mapGeneratedTagsToDomain(items, now)
	if len(tags) != 1 {
		t.Fatalf("expected 1 tag, got %d", len(tags))
	}
	if tags[0].ID != "t1" || tags[0].TagName != "tag1" || float32(tags[0].Confidence) != 0.95 || !tags[0].CreatedAt.Equal(now) {
		t.Errorf("unexpected mapped tag: %+v", tags[0])
	}
}

func TestMapTagsToUpsertItems(t *testing.T) {
	items := []mqhub_connect.GeneratedTag{
		{ID: "t1", Name: "tag1", Confidence: 0.95},
	}
	upserts := mapTagsToUpsertItems(items)
	if len(upserts) != 1 {
		t.Fatalf("expected 1 item, got %d", len(upserts))
	}
	if upserts[0].Name != "tag1" || upserts[0].Confidence != 0.95 {
		t.Errorf("unexpected upsert item: %+v", upserts[0])
	}
}

func TestBuildGenerateTagsRequest(t *testing.T) {
	article := &domain.ArticleContent{
		Title:   "Test Title",
		Content: "Test Content",
		FeedID:  "feed-1",
	}
	req := buildGenerateTagsRequest("art-1", article, 5000)
	if req.ArticleID != "art-1" || req.Title != "Test Title" || req.Content != "Test Content" || req.FeedID != "feed-1" || req.TimeoutMs != 5000 {
		t.Errorf("unexpected generated request: %+v", req)
	}
}

type allowAllQuota struct{}

func (allowAllQuota) AcquireGeneration(context.Context) (func(), error) { return func() {}, nil }

type countingQuota struct {
	budget   int
	acquires int
	released int
}

func (q *countingQuota) AcquireGeneration(context.Context) (func(), error) {
	q.acquires++
	if q.budget <= 0 {
		return nil, &article_tags_quota_port.BudgetExhaustedError{RetryAfter: time.Second}
	}
	q.budget--
	return func() { q.released++ }, nil
}

func successfulTagger() *stubTagger {
	resp := &mqhub_connect.GenerateTagsResponse{
		Success: true,
		Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "generated", Confidence: 0.9}},
	}
	return &stubTagger{enabled: true, responses: []*mqhub_connect.GenerateTagsResponse{resp, resp, resp, resp, resp}}
}

func TestFetchArticleTags_GenerationIsChargedAndBoundedByBudget(t *testing.T) {
	db := &stubDB{fetchTagsResult: []*domain.FeedTag{}, fetchArticle: &domain.ArticleContent{ID: "a", FeedID: "f"}}
	tagger := successfulTagger()
	quota := &countingQuota{budget: 2}
	gw := newTestTagsGateway(db, db, tagger, DefaultConfig(), quota)

	refused := 0
	for i := 0; i < 5; i++ {
		_, err := gw.FetchArticleTags(context.Background(), "article-"+string(rune('a'+i)))
		if errors.Is(err, article_tags_quota_port.ErrBudgetExhausted) {
			refused++
		}
	}

	if tagger.callCount != 2 {
		t.Errorf("expected exactly 2 generations, got %d", tagger.callCount)
	}
	if refused != 3 {
		t.Errorf("expected 3 refusals, got %d", refused)
	}
	if quota.released != 2 {
		t.Errorf("expected both slots released, got %d", quota.released)
	}
}

func TestFetchArticleTags_StoredTagsAreNeverCharged(t *testing.T) {
	db := &stubDB{fetchTagsResult: []*domain.FeedTag{{ID: "t", TagName: "stored"}}}
	quota := &countingQuota{}
	gw := newTestTagsGateway(db, db, successfulTagger(), DefaultConfig(), quota)

	for i := 0; i < 20; i++ {
		tags, err := gw.FetchArticleTags(context.Background(), "article-1")
		if err != nil || len(tags) != 1 {
			t.Fatalf("stored read failed: %v %v", tags, err)
		}
	}
	if quota.acquires != 0 {
		t.Errorf("stored reads must not touch the quota, got %d acquires", quota.acquires)
	}
}

func TestFetchArticleTags_DisabledGenerationIsNeverCharged(t *testing.T) {
	db := &stubDB{fetchTagsResult: []*domain.FeedTag{}}
	quota := &countingQuota{}
	gw := newTestTagsGateway(db, db, &stubTagger{enabled: false}, DefaultConfig(), quota)

	if _, err := gw.FetchArticleTags(context.Background(), "article-1"); err != nil {
		t.Fatal(err)
	}
	if quota.acquires != 0 {
		t.Errorf("got %d acquires", quota.acquires)
	}
}

func TestFetchArticleTags_SlotReleasedOnErrorCancelAndPanic(t *testing.T) {
	db := &stubDB{fetchTagsResult: []*domain.FeedTag{}, fetchArticle: &domain.ArticleContent{ID: "a", FeedID: "f"}}
	cfg := DefaultConfig()
	cfg.RetryBackoff = time.Millisecond

	t.Run("generator error", func(t *testing.T) {
		quota := &countingQuota{budget: 1}
		tagger := &stubTagger{enabled: true, errors: []error{errors.New("boom"), errors.New("boom")}}
		gw := newTestTagsGateway(db, db, tagger, cfg, quota)
		_, _ = gw.FetchArticleTags(context.Background(), "a")
		if quota.released != 1 {
			t.Errorf("released=%d", quota.released)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		released := make(chan struct{})
		quota := &atomicCountingQuota{onRelease: func() { close(released) }}
		tagger := &blockingContextTagger{
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		gw := newTestTagsGateway(db, db, tagger, cfg, quota)
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := gw.FetchArticleTags(ctx, "a")
			errCh <- err
		}()
		<-tagger.entered
		cancel()
		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled, got %v", err)
		}
		close(tagger.release)
		select {
		case <-released:
		case <-time.After(2 * time.Second):
			t.Fatal("quota slot was not released after shared generation ended")
		}
		if quota.acquires.Load() != 1 || quota.released.Load() != 1 {
			t.Errorf("acquires=%d released=%d, want 1/1", quota.acquires.Load(), quota.released.Load())
		}
	})

	t.Run("panic", func(t *testing.T) {
		quota := &countingQuota{budget: 1}
		gw := newTestTagsGateway(db, db, panicTagger{}, cfg, quota)
		func() {
			defer func() { _ = recover() }()
			_, _ = gw.FetchArticleTags(context.Background(), "a")
		}()
		if quota.released != 1 {
			t.Errorf("released=%d", quota.released)
		}
	})
}

type panicTagger struct{}

func (panicTagger) IsEnabled() bool { return true }

func (panicTagger) GenerateTagsForArticle(context.Context, mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	panic("tagger exploded")
}

func TestNewFetchArticleTagsGateway_PanicsWithoutQuotaPort(t *testing.T) {
	db := &stubDB{}
	defer func() {
		if recover() == nil {
			t.Error("expected a panic for a nil quota port")
		}
	}()
	newTestTagsGateway(db, db, &stubTagger{}, DefaultConfig(), nil)
}

// --- shared generation cancellation and quota tests ---

type sharedCtxKey struct{}

type atomicCountingQuota struct {
	acquires  atomic.Int32
	released  atomic.Int32
	onRelease func()
}

func (q *atomicCountingQuota) AcquireGeneration(_ context.Context) (func(), error) {
	q.acquires.Add(1)
	return func() {
		q.released.Add(1)
		if q.onRelease != nil {
			q.onRelease()
		}
	}, nil
}

type blockingContextTagger struct {
	entered   chan struct{}
	enterOnce sync.Once
	calls     atomic.Int32
	release   chan struct{}
	mu        sync.Mutex
	seenCtx   context.Context
}

func (t *blockingContextTagger) IsEnabled() bool { return true }

func (t *blockingContextTagger) GenerateTagsForArticle(ctx context.Context, _ mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	t.calls.Add(1)
	t.mu.Lock()
	t.seenCtx = ctx
	t.mu.Unlock()
	t.enterOnce.Do(func() { close(t.entered) })
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.release:
		return &mqhub_connect.GenerateTagsResponse{
			Success: true,
			Tags: []mqhub_connect.GeneratedTag{
				{ID: "t1", Name: "golang", Confidence: 0.95},
			},
		}, nil
	}
}

func (t *blockingContextTagger) capturedContext() context.Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.seenCtx
}

type singleArticleDB struct {
	article      *domain.ArticleContent
	tagReads     atomic.Int32
	onSecondRead func()
}

func (d *singleArticleDB) FetchArticleTags(_ context.Context, _ string) ([]*domain.FeedTag, error) {
	if d.tagReads.Add(1) == 2 && d.onSecondRead != nil {
		d.onSecondRead()
	}
	return []*domain.FeedTag{}, nil
}

func (d *singleArticleDB) FetchArticleByID(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return withDefaultTestURL(d.article), nil
}

func (d *singleArticleDB) UpsertArticleTags(_ context.Context, _ string, _ string, _ []domain.TagUpsert) (int32, error) {
	return 0, nil
}

func TestFetchArticleTags_FirstCallerCancel_SecondCallerGetsTagsAndSingleQuotaCharge(t *testing.T) {
	caller2CheckedDB := make(chan struct{})
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-shared-cancel",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
		onSecondRead: func() { close(caller2CheckedDB) },
	}
	tagger := &blockingContextTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	quota := &atomicCountingQuota{}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2 := context.Background()

	type result struct {
		tags []*domain.FeedTag
		err  error
	}
	res1 := make(chan result, 1)
	res2 := make(chan result, 1)

	go func() {
		tags, err := gw.FetchArticleTags(ctx1, "article-shared-cancel")
		res1 <- result{tags: tags, err: err}
	}()

	<-tagger.entered

	go func() {
		tags, err := gw.FetchArticleTags(ctx2, "article-shared-cancel")
		res2 <- result{tags: tags, err: err}
	}()

	<-caller2CheckedDB
	// Give caller 2 time to enter singleflight and wait on caller 1's flight.
	time.Sleep(50 * time.Millisecond)

	cancel1()

	var r1 result
	select {
	case r1 = <-res1:
	case <-time.After(2 * time.Second):
		close(tagger.release)
		t.Fatal("cancelled caller 1 did not return promptly")
	}

	close(tagger.release)
	r2 := <-res2

	t.Logf("caller1: len(tags)=%d err=%v", len(r1.tags), r1.err)
	t.Logf("caller2: len(tags)=%d err=%v", len(r2.tags), r2.err)
	t.Logf("quota: acquires=%d released=%d tagger_calls=%d",
		quota.acquires.Load(), quota.released.Load(), tagger.calls.Load())

	if !errors.Is(r1.err, context.Canceled) {
		t.Errorf("caller 1 expected context.Canceled, got tags=%d err=%v", len(r1.tags), r1.err)
	}
	if r2.err != nil || len(r2.tags) != 1 || r2.tags[0].TagName != "golang" {
		t.Errorf("caller 2 expected generated tag 'golang' with nil error after caller 1 cancelled, got len=%d err=%v", len(r2.tags), r2.err)
	}
	if quota.acquires.Load() != 1 {
		t.Errorf("expected 1 quota charge for singleflight-deduplicated generation, got %d (tagger calls=%d)",
			quota.acquires.Load(), tagger.calls.Load())
	}
	if quota.released.Load() != 1 {
		t.Errorf("expected 1 quota release after shared generation finished, got %d", quota.released.Load())
	}
	if tagger.calls.Load() != 1 {
		t.Errorf("expected 1 tagger call, got %d", tagger.calls.Load())
	}
}

func TestFetchArticleTags_ConcurrentSameArticle_Control(t *testing.T) {
	caller2CheckedDB := make(chan struct{})
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-control",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
		onSecondRead: func() { close(caller2CheckedDB) },
	}
	tagger := &blockingContextTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	quota := &atomicCountingQuota{}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	type result struct {
		tags []*domain.FeedTag
		err  error
	}
	res1 := make(chan result, 1)
	res2 := make(chan result, 1)

	go func() {
		tags, err := gw.FetchArticleTags(context.Background(), "article-control")
		res1 <- result{tags: tags, err: err}
	}()

	<-tagger.entered

	go func() {
		tags, err := gw.FetchArticleTags(context.Background(), "article-control")
		res2 <- result{tags: tags, err: err}
	}()

	<-caller2CheckedDB
	time.Sleep(50 * time.Millisecond)
	close(tagger.release)

	r1 := <-res1
	r2 := <-res2

	t.Logf("control caller1: len(tags)=%d err=%v", len(r1.tags), r1.err)
	t.Logf("control caller2: len(tags)=%d err=%v", len(r2.tags), r2.err)
	t.Logf("control quota: acquires=%d released=%d tagger_calls=%d",
		quota.acquires.Load(), quota.released.Load(), tagger.calls.Load())

	if r1.err != nil || len(r1.tags) != 1 || r1.tags[0].TagName != "golang" {
		t.Fatalf("caller 1 unexpected result: tags=%v err=%v", r1.tags, r1.err)
	}
	if r2.err != nil || len(r2.tags) != 1 || r2.tags[0].TagName != "golang" {
		t.Fatalf("caller 2 unexpected result: tags=%v err=%v", r2.tags, r2.err)
	}
	if tagger.calls.Load() != 1 {
		t.Errorf("expected singleflight to call tagger once, got %d", tagger.calls.Load())
	}
}

func TestFetchArticleTags_SecondCallerCancel_ReturnsContextErrorWhileFirstGetsTags(t *testing.T) {
	caller2CheckedDB := make(chan struct{})
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-second-cancel",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
		onSecondRead: func() { close(caller2CheckedDB) },
	}
	tagger := &blockingContextTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	quota := &atomicCountingQuota{}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	ctx2, cancel2 := context.WithCancel(context.Background())

	type result struct {
		tags []*domain.FeedTag
		err  error
	}
	res1 := make(chan result, 1)
	res2 := make(chan result, 1)

	go func() {
		tags, err := gw.FetchArticleTags(context.Background(), "article-second-cancel")
		res1 <- result{tags: tags, err: err}
	}()

	<-tagger.entered

	go func() {
		tags, err := gw.FetchArticleTags(ctx2, "article-second-cancel")
		res2 <- result{tags: tags, err: err}
	}()

	<-caller2CheckedDB
	time.Sleep(50 * time.Millisecond)

	cancel2()

	var r2 result
	select {
	case r2 = <-res2:
	case <-time.After(2 * time.Second):
		close(tagger.release)
		t.Fatal("cancelled caller 2 did not return promptly")
	}

	close(tagger.release)
	r1 := <-res1

	if !errors.Is(r2.err, context.Canceled) {
		t.Errorf("caller 2 expected context.Canceled, got tags=%d err=%v", len(r2.tags), r2.err)
	}
	if r1.err != nil || len(r1.tags) != 1 || r1.tags[0].TagName != "golang" {
		t.Errorf("caller 1 expected generated tag 'golang' with nil error, got len=%d err=%v", len(r1.tags), r1.err)
	}
	if quota.acquires.Load() != 1 || quota.released.Load() != 1 {
		t.Errorf("quota acquires=%d released=%d, want 1/1", quota.acquires.Load(), quota.released.Load())
	}
}

func TestFetchArticleTags_SharedContext_PreservesValuesAndSetsDeadline(t *testing.T) {
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-shared-ctx",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
	}
	tagger := &blockingContextTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	released := make(chan struct{})
	quota := &atomicCountingQuota{onRelease: func() { close(released) }}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	cfg.TagGenerationTimeoutMs = 5000
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), sharedCtxKey{}, "kept"))
	done := make(chan error, 1)
	go func() {
		_, err := gw.FetchArticleTags(ctx, "article-shared-ctx")
		done <- err
	}()

	<-tagger.entered
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled for cancelled caller, got %v", err)
	}

	seen := tagger.capturedContext()
	if seen == nil {
		close(tagger.release)
		t.Fatal("tagger did not capture context")
	}
	if seen.Err() != nil {
		t.Errorf("shared generation context must not cancel with first caller, got %v", seen.Err())
	}
	if got := seen.Value(sharedCtxKey{}); got != "kept" {
		t.Errorf("shared generation context value = %v, want %q", got, "kept")
	}
	deadline, ok := seen.Deadline()
	wantMax := articleReadTimeout + mqhub_connect.TagGenerationCallTimeout(cfg.TagGenerationTimeoutMs) + tagStoreTimeout
	if !ok {
		t.Error("shared generation context must have a deadline derived from TagGenerationTimeoutMs")
	} else if remaining := time.Until(deadline); remaining <= 5*time.Second || remaining > wantMax {
		t.Errorf("shared generation deadline remaining = %v, want in (5s, %v]", remaining, wantMax)
	}

	close(tagger.release)
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("quota slot was not released after shared generation ended")
	}
}

func TestFetchArticleTags_AlreadyCancelledContext_ReturnsErrorWithoutChargingQuota(t *testing.T) {
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-already-cancelled",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
	}
	tagger := &blockingContextTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	quota := &atomicCountingQuota{}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	tags, err := gw.FetchArticleTags(ctx, "article-already-cancelled")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got tags=%d err=%v", len(tags), err)
	}
	if quota.acquires.Load() != 0 {
		t.Errorf("expected 0 quota charges for already-cancelled caller, got %d", quota.acquires.Load())
	}
	if tagger.calls.Load() != 0 {
		t.Errorf("expected 0 tagger calls for already-cancelled caller, got %d", tagger.calls.Load())
	}
}

// --- shared deadline and panic logging tests ---

type timedStoreDB struct {
	article      *domain.ArticleContent
	upsertDelay  time.Duration
	mu           sync.Mutex
	upsertCalled bool
	upsertTags   []domain.TagUpsert
	upsertErr    error
}

func (d *timedStoreDB) FetchArticleTags(_ context.Context, _ string) ([]*domain.FeedTag, error) {
	return []*domain.FeedTag{}, nil
}

func (d *timedStoreDB) FetchArticleByID(_ context.Context, _ string) (*domain.ArticleContent, error) {
	return withDefaultTestURL(d.article), nil
}

func (d *timedStoreDB) UpsertArticleTags(ctx context.Context, _ string, _ string, tags []domain.TagUpsert) (int32, error) {
	var err error
	if d.upsertDelay > 0 {
		timer := time.NewTimer(d.upsertDelay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-timer.C:
			err = ctx.Err()
		}
	} else {
		err = ctx.Err()
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.upsertCalled = true
	d.upsertTags = tags
	d.upsertErr = err
	if err != nil {
		return 0, err
	}
	return 0, nil
}

func (d *timedStoreDB) upsertResult() (called bool, tags []domain.TagUpsert, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.upsertCalled, d.upsertTags, d.upsertErr
}

type slowAttemptTagger struct {
	delays    []time.Duration
	errors    []error
	responses []*mqhub_connect.GenerateTagsResponse
	calls     atomic.Int32
}

func (t *slowAttemptTagger) IsEnabled() bool { return true }

func (t *slowAttemptTagger) GenerateTagsForArticle(ctx context.Context, _ mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	idx := int(t.calls.Add(1) - 1)
	if idx < len(t.delays) && t.delays[idx] > 0 {
		timer := time.NewTimer(t.delays[idx])
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	if idx < len(t.errors) && t.errors[idx] != nil {
		return nil, t.errors[idx]
	}
	if idx < len(t.responses) {
		return t.responses[idx], nil
	}
	return &mqhub_connect.GenerateTagsResponse{Success: false, ErrorMessage: "no response configured"}, nil
}

func TestFetchArticleTags_SlowFirstAttemptStillRetriesAndStores(t *testing.T) {
	db := &timedStoreDB{
		article: &domain.ArticleContent{
			ID:      "article-slow-retry",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
		upsertDelay: 10 * time.Millisecond,
	}
	tagger := &slowAttemptTagger{
		delays: []time.Duration{180 * time.Millisecond, 10 * time.Millisecond},
		errors: []error{errors.New("temporary failure"), nil},
		responses: []*mqhub_connect.GenerateTagsResponse{
			nil,
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "golang", Confidence: 0.95}},
			},
		},
	}
	cfg := DefaultConfig()
	cfg.TagGenerationTimeoutMs = 200
	cfg.MaxRetries = 1
	cfg.RetryBackoff = 20 * time.Millisecond

	gw := newTestTagsGateway(db, db, tagger, cfg, &atomicCountingQuota{})
	tags, err := gw.FetchArticleTags(context.Background(), "article-slow-retry")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tags) != 1 || tags[0].TagName != "golang" {
		t.Errorf("expected retry to return generated tag 'golang', got len=%d", len(tags))
	}
	if got := tagger.calls.Load(); got != 2 {
		t.Errorf("expected 2 generation attempts, got %d", got)
	}
	called, stored, upsertErr := db.upsertResult()
	if !called {
		t.Error("expected UpsertArticleTags to be called after retry succeeded")
	}
	if upsertErr != nil {
		t.Errorf("expected UpsertArticleTags to succeed, got %v", upsertErr)
	}
	if len(stored) != 1 {
		t.Errorf("expected 1 stored tag, got %d", len(stored))
	}
}

func TestFetchArticleTags_SlowFirstAttemptStillStoresGeneratedTags(t *testing.T) {
	db := &timedStoreDB{
		article: &domain.ArticleContent{
			ID:      "article-slow-store",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
		upsertDelay: 40 * time.Millisecond,
	}
	tagger := &slowAttemptTagger{
		delays: []time.Duration{180 * time.Millisecond},
		responses: []*mqhub_connect.GenerateTagsResponse{
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "golang", Confidence: 0.95}},
			},
		},
	}
	cfg := DefaultConfig()
	cfg.TagGenerationTimeoutMs = 200
	cfg.MaxRetries = 0

	gw := newTestTagsGateway(db, db, tagger, cfg, &atomicCountingQuota{})
	tags, err := gw.FetchArticleTags(context.Background(), "article-slow-store")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tags) != 1 || tags[0].TagName != "golang" {
		t.Fatalf("expected generated tag 'golang', got len=%d", len(tags))
	}
	called, stored, upsertErr := db.upsertResult()
	if !called {
		t.Fatal("expected UpsertArticleTags to be called")
	}
	if upsertErr != nil {
		t.Errorf("expected UpsertArticleTags to succeed after slow generation, got %v", upsertErr)
	}
	if len(stored) != 1 {
		t.Errorf("expected 1 stored tag, got %d", len(stored))
	}
}

func TestFetchArticleTags_NormalGenerationStoresTags_Control(t *testing.T) {
	db := &timedStoreDB{
		article: &domain.ArticleContent{
			ID:      "article-normal-store",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
	}
	tagger := &slowAttemptTagger{
		responses: []*mqhub_connect.GenerateTagsResponse{
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "golang", Confidence: 0.95}},
			},
		},
	}
	cfg := DefaultConfig()
	cfg.TagGenerationTimeoutMs = 200
	cfg.MaxRetries = 1
	cfg.RetryBackoff = 10 * time.Millisecond

	gw := newTestTagsGateway(db, db, tagger, cfg, &atomicCountingQuota{})
	tags, err := gw.FetchArticleTags(context.Background(), "article-normal-store")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tags) != 1 || tags[0].TagName != "golang" {
		t.Fatalf("expected generated tag 'golang', got len=%d", len(tags))
	}
	called, stored, upsertErr := db.upsertResult()
	if !called || upsertErr != nil || len(stored) != 1 {
		t.Errorf("expected stored tag on normal generation, got called=%v err=%v len=%d", called, upsertErr, len(stored))
	}
}

type panicOnReleaseTagger struct {
	entered   chan struct{}
	enterOnce sync.Once
	release   chan struct{}
	value     any
}

func (t *panicOnReleaseTagger) IsEnabled() bool { return true }

func (t *panicOnReleaseTagger) GenerateTagsForArticle(context.Context, mqhub_connect.GenerateTagsRequest) (*mqhub_connect.GenerateTagsResponse, error) {
	t.enterOnce.Do(func() { close(t.entered) })
	<-t.release
	panic(t.value)
}

func captureLoggerOutput(t *testing.T, fn func()) string {
	t.Helper()
	origStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe failed: %v", err)
	}
	os.Stdout = w
	logger.InitLogger()
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		_ = w.Close()
		os.Stdout = origStdout
		logger.InitLogger()
	}
	defer restore()

	fn()
	restore()

	out, readErr := io.ReadAll(r)
	_ = r.Close()
	if readErr != nil {
		t.Fatalf("failed to read captured logs: %v", readErr)
	}
	return string(out)
}

func parseErrorLogLines(raw string) []map[string]any {
	var errs []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if lvl, ok := entry["level"].(string); ok && lvl == "ERROR" {
			errs = append(errs, entry)
		}
	}
	return errs
}

func TestFetchArticleTags_SharedPanic_LoggedOnceWithStackWhenNoCallerWaits(t *testing.T) {
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-panic-orphan",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
	}
	tagger := &panicOnReleaseTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		value:   "shared worker boom",
	}
	released := make(chan struct{})
	quota := &atomicCountingQuota{onRelease: func() { close(released) }}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	out := captureLoggerOutput(t, func() {
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := gw.FetchArticleTags(ctx, "article-panic-orphan")
			errCh <- err
		}()
		<-tagger.entered
		cancel()
		if err := <-errCh; !errors.Is(err, context.Canceled) {
			t.Errorf("expected context.Canceled for departed caller, got %v", err)
		}
		close(tagger.release)
		select {
		case <-released:
		case <-time.After(2 * time.Second):
			t.Fatal("quota slot was not released after panic")
		}
	})

	errs := parseErrorLogLines(out)
	if len(errs) != 1 {
		t.Fatalf("expected 1 ERROR log for orphaned panic, got %d (output=%s)", len(errs), out)
	}
	if got := errs[0]["panic"]; got != "shared worker boom" {
		t.Errorf("expected panic value %q in log, got %v", "shared worker boom", got)
	}
	stack, _ := errs[0]["stack"].(string)
	if !strings.Contains(stack, "goroutine ") || !strings.Contains(stack, "panicOnReleaseTagger") {
		t.Errorf("expected original stack trace in log, got %q", stack)
	}
}

func TestFetchArticleTags_SharedPanic_LoggedOnceWithStackWithWaiter(t *testing.T) {
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-panic-waiter",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
	}
	tagger := &panicOnReleaseTagger{
		entered: make(chan struct{}),
		release: make(chan struct{}),
		value:   "shared waiter boom",
	}
	quota := &atomicCountingQuota{}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, quota)

	var recovered any
	out := captureLoggerOutput(t, func() {
		close(tagger.release)
		func() {
			defer func() { recovered = recover() }()
			_, _ = gw.FetchArticleTags(context.Background(), "article-panic-waiter")
		}()
	})

	if recovered != "shared waiter boom" {
		t.Errorf("expected waiting caller to receive panic %q, got %v", "shared waiter boom", recovered)
	}
	errs := parseErrorLogLines(out)
	if len(errs) != 1 {
		t.Fatalf("expected 1 ERROR log for panic with waiting caller, got %d (output=%s)", len(errs), out)
	}
	if got := errs[0]["panic"]; got != "shared waiter boom" {
		t.Errorf("expected panic value %q in log, got %v", "shared waiter boom", got)
	}
	stack, _ := errs[0]["stack"].(string)
	if !strings.Contains(stack, "goroutine ") || !strings.Contains(stack, "panicOnReleaseTagger") {
		t.Errorf("expected original stack trace in log, got %q", stack)
	}
}

func TestFetchArticleTags_NoPanic_NoErrorLog_Control(t *testing.T) {
	db := &singleArticleDB{
		article: &domain.ArticleContent{
			ID:      "article-no-panic",
			Title:   "Title",
			Content: "Body",
			FeedID:  "feed-1",
		},
	}
	tagger := &slowAttemptTagger{
		responses: []*mqhub_connect.GenerateTagsResponse{
			{
				Success: true,
				Tags:    []mqhub_connect.GeneratedTag{{ID: "t1", Name: "golang", Confidence: 0.95}},
			},
		},
	}
	cfg := DefaultConfig()
	cfg.MaxRetries = 0
	gw := newTestTagsGateway(db, db, tagger, cfg, &atomicCountingQuota{})

	out := captureLoggerOutput(t, func() {
		tags, err := gw.FetchArticleTags(context.Background(), "article-no-panic")
		if err != nil || len(tags) != 1 {
			t.Fatalf("unexpected result: tags=%v err=%v", tags, err)
		}
	})

	errs := parseErrorLogLines(out)
	if len(errs) != 0 {
		t.Errorf("expected 0 ERROR logs on normal generation, got %d (output=%s)", len(errs), out)
	}
}
