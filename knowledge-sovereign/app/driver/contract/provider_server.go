//go:build contract

package contract

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"knowledge-sovereign/driver/sovereign_db"
	sovereignv1connect "knowledge-sovereign/gen/proto/services/sovereign/v1/sovereignv1connect"
	"knowledge-sovereign/handler"
	"knowledge-sovereign/internal/httpserver"
)

// The provider under verification is the real thing: the generated
// Connect-RPC handler wrapping handler.SovereignHandler, plus the real admin
// REST handlers. What is faked is the database, not the wire.
//
// This distinction is the whole point. A hand-written HTTP stub encodes what
// its author believed the contract to be, so a consumer can pin a field the
// proto has never had and the gate still reports green — which is how six
// interactions came to require a `success` field that
// AppendKnowledgeEventResponse does not define. Responses built by the
// generated protojson marshaler cannot carry a field that is not in the
// proto, so a proto change now invalidates the pact instead of passing
// silently past it.

// fakeRepo serves the fixtures the consumer pacts describe. It embeds
// handler.ReadDB so the compiler accepts it without ~50 stub methods; an RPC
// that reaches an un-overridden method nil-panics, which is the loud failure
// we want — it means a pact exercises a path this fixture never modelled.
type fakeRepo struct {
	handler.ReadDB

	// rejectMutation is flipped by the "mutation is rejected" provider state.
	rejectMutation bool

	// appendSeq is the sequence AppendKnowledgeEvent returns; the per-event
	// provider states set it so each pact pins the seq it saw. Zero means the
	// default (123).
	appendSeq int64
}

const (
	fixtureSnapshotID   = "11111111-2222-3333-4444-555555555555"
	fixtureItemsSum     = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fixtureDigestSum    = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	fixtureRecallSum    = "sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	fixtureUserID       = "22222222-2222-2222-2222-222222222222"
	fixtureArticleID    = "33333333-3333-3333-3333-333333333333"
	fixtureThemeID      = "44444444-4444-4444-4444-444444444444"
	fixtureAnnotationID = "55555555-5555-5555-5555-555555555555"
	fixtureOriginID     = "66666666-6666-6666-6666-666666666666"
	fixtureBuildRef     = "staging"
	fixtureSchemaVer    = "00009"
	fixtureEventSeq     = int64(1)
	fixtureRetentionTbl = "knowledge_events"
	fixtureRetentionPar = "knowledge_events_y2025m01"
)

func fixtureTime() time.Time {
	return time.Date(2026, 4, 23, 0, 0, 0, 0, time.UTC)
}

// --- MutationRepository: every mutation RPC routes through one of these ---

// errMutationRejected is what the "mutation is rejected" provider state
// produces. The handler turns a repository error into success=false plus an
// error_message, both of which are real fields of the response proto.
var errMutationRejected = errors.New("projection version mismatch")

func (f *fakeRepo) mutationResult() error {
	if f.rejectMutation {
		return errMutationRejected
	}
	return nil
}

func (f *fakeRepo) UpsertKnowledgeHomeItem(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) DismissKnowledgeHomeItem(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) ClearSupersedeState(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) UpsertTodayDigest(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) UpsertRecallCandidate(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) SnoozeRecallCandidate(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) DismissRecallCandidate(context.Context, json.RawMessage) error {
	return f.mutationResult()
}
func (f *fakeRepo) PatchKnowledgeHomeItemURL(context.Context, json.RawMessage) error {
	return f.mutationResult()
}

// --- Events ---

// AppendKnowledgeEvent returns a non-zero sequence: alt-backend's URL-backfill
// SkippedDuplicate counter (ADR-000869) reads seq > 0 as "genuinely appended"
// and seq == 0 as a dedupe-registry hit, so the pact pins the field.
func (f *fakeRepo) AppendKnowledgeEvent(context.Context, sovereign_db.KnowledgeEvent) (int64, error) {
	if f.appendSeq != 0 {
		return f.appendSeq, nil
	}
	return 123, nil
}

// --- Trail read path ---

func (f *fakeRepo) GetTrailFootprints(_ context.Context, userID uuid.UUID, _ string, _ int, filterTags []string) ([]sovereign_db.TrailFootprint, string, bool, error) {
	return []sovereign_db.TrailFootprint{{
		UserID:          userID,
		FootprintKey:    "open:article:1",
		Verb:            "read",
		ItemKey:         "article:1",
		OccurredAt:      time.Date(2026, 6, 10, 9, 12, 0, 0, time.UTC),
		Wear:            "worn",
		ContactCount:    2,
		FirstOccurredAt: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
	}}, "", false, nil
}

func (f *fakeRepo) GetLatestOpenTrailBranchesForAnchors(context.Context, uuid.UUID, []string) ([]sovereign_db.TrailBranch, error) {
	return []sovereign_db.TrailBranch{fixtureBranch()}, nil
}

func (f *fakeRepo) GetOpenTrailBranchesForAnchor(context.Context, uuid.UUID, string, int) ([]sovereign_db.TrailBranch, error) {
	b := fixtureBranch()
	b.Why = `Because you read "US military courts in the UK" — joins rust`
	b.TargetTitle = "Async Rust"
	return []sovereign_db.TrailBranch{b}, nil
}

// --- Reading read path ---

func (f *fakeRepo) GetActiveReadingQueue(_ context.Context, userID uuid.UUID, _ time.Time) ([]sovereign_db.ReadingQueueItem, error) {
	queuedAt := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	return []sovereign_db.ReadingQueueItem{{
		UserID:             userID,
		ArticleID:          uuid.MustParse("33333333-3333-3333-3333-333333333333"),
		QueuedAt:           queuedAt,
		ExpiresAt:          queuedAt.Add(48 * time.Hour),
		QueuePolicyVersion: 1,
	}}, nil
}

func (f *fakeRepo) CountReadingSourcesSince(context.Context, uuid.UUID, time.Time) (int, error) {
	return 3, nil
}

func (f *fakeRepo) ListReadingSourcesInWindow(_ context.Context, _ uuid.UUID, _, _ time.Time, limit int, newestFirst bool) ([]sovereign_db.ReadingSource, error) {
	// The limit/newest_first pact asks for the most recent reads; honoring the
	// parameters (rather than ignoring them) makes the fixture fail loudly if
	// the handler stops forwarding them.
	firstReadAt := time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)
	if limit > 0 && newestFirst {
		firstReadAt = time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	}
	return []sovereign_db.ReadingSource{
		{
			UserID:          uuid.MustParse(fixtureUserID),
			TenantID:        uuid.MustParse(fixtureUserID),
			ArticleID:       uuid.MustParse(fixtureArticleID),
			FirstReadAt:     firstReadAt,
			ReadRuleVersion: 1,
		},
	}, nil
}

// ListReadingAnnotations serves two shapes from one state: a lookup by
// annotation id returns the bare takeaway, a keyset page returns the one that
// carries hidden/resolved state.
func (f *fakeRepo) ListReadingAnnotations(_ context.Context, userID uuid.UUID, p sovereign_db.ListReadingAnnotationsParams) ([]sovereign_db.ReadingAnnotation, error) {
	ann := sovereign_db.ReadingAnnotation{
		UserID:       userID,
		AnnotationID: uuid.MustParse(fixtureAnnotationID),
		ArticleID:    uuid.MustParse(fixtureArticleID),
		Stance:       "question",
		CreatedAt:    time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC),
	}
	if len(p.AnnotationIDs) > 0 {
		return []sovereign_db.ReadingAnnotation{ann}, nil
	}
	hidden := time.Date(2026, 11, 21, 8, 0, 0, 0, time.UTC)
	resolved := time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)
	ann.Excerpt, ann.Note = "excerpt", "note"
	ann.HiddenAt, ann.ResolvedAt, ann.ResolutionNote = &hidden, &resolved, "answered"
	return []sovereign_db.ReadingAnnotation{ann}, nil
}

func (f *fakeRepo) ListReadingThemeIdsForArticles(context.Context, uuid.UUID, []uuid.UUID) ([]sovereign_db.ReadingArticleThemes, error) {
	return []sovereign_db.ReadingArticleThemes{{
		ArticleID: uuid.MustParse(fixtureArticleID),
		ThemeIDs:  []uuid.UUID{uuid.MustParse(fixtureThemeID)},
	}}, nil
}

func (f *fakeRepo) ListReadingConnections(_ context.Context, _ uuid.UUID, originIDs []uuid.UUID, _ int) ([]sovereign_db.ReadingConnection, []uuid.UUID, error) {
	proposed := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	judged := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	return []sovereign_db.ReadingConnection{{
		OriginArticleID:  uuid.MustParse(fixtureOriginID),
		TargetArticleID:  uuid.MustParse(fixtureArticleID),
		ThresholdVersion: 1,
		Similarity:       0.82,
		Representation:   "first_chunk",
		Rank:             1,
		Proposed:         true,
		ProposedAt:       &proposed,
		Judgment:         "connected",
		JudgedAt:         &judged,
	}}, []uuid.UUID{uuid.MustParse(fixtureOriginID)}, nil
}

func (f *fakeRepo) ListReadingThemes(_ context.Context, userID uuid.UUID, _ int) ([]sovereign_db.ReadingTheme, error) {
	openedAt := fixtureTime()
	return []sovereign_db.ReadingTheme{
		{
			UserID:            userID,
			TenantID:          uuid.MustParse(fixtureSnapshotID),
			ThemeID:           uuid.MustParse(fixtureSnapshotID),
			Title:             "Distributed Systems",
			LatestVersion:     1,
			ArticleCount:      3,
			CreatedAt:         fixtureTime(),
			UpdatedAt:         fixtureTime(),
			LastOpenedAt:      &openedAt,
			LastOpenedVersion: 1,
		},
	}, nil
}

func fixtureBranch() sovereign_db.TrailBranch {
	return sovereign_db.TrailBranch{
		BranchKey:     "cluster:u:article:z",
		AnchorItemKey: "article:1",
		RelationKind:  "cluster",
		Why:           "Joins a topic you follow.",
		Confidence:    "plausible",
		TargetItemKey: "article:z",
		EvidenceRefs: []sovereign_db.TrailEvidenceRef{
			{RefID: "rust", Label: "rust", Kind: "tag"},
		},
	}
}

// --- Admin REST repositories ---
//
// These are declared explicitly rather than embedded: SnapshotRepository,
// RetentionRepository and StorageRepository overlap on several method names,
// and a promoted method that is ambiguous does not satisfy an interface.

func (f *fakeRepo) InsertSnapshot(context.Context, *sovereign_db.SnapshotMetadata) error { return nil }
func (f *fakeRepo) UpdateSnapshotStatus(context.Context, uuid.UUID, string) error        { return nil }
func (f *fakeRepo) GetTableRowCount(context.Context, string) (int, error)                { return 0, nil }
func (f *fakeRepo) GetMaxEventSeq(context.Context) (int64, error)                        { return fixtureEventSeq, nil }
func (f *fakeRepo) ExportTableToWriter(context.Context, string, io.Writer) (int64, error) {
	return 0, nil
}

func (f *fakeRepo) GetActiveProjectionVersion(context.Context) (*sovereign_db.ProjectionVersion, error) {
	return &sovereign_db.ProjectionVersion{Version: 1, Status: "active"}, nil
}

func (f *fakeRepo) GetLatestValidSnapshot(context.Context) (*sovereign_db.SnapshotMetadata, error) {
	s := fixtureSnapshot()
	return &s, nil
}

func (f *fakeRepo) ListSnapshots(context.Context, int) ([]sovereign_db.SnapshotMetadata, error) {
	return []sovereign_db.SnapshotMetadata{fixtureSnapshot()}, nil
}

func fixtureSnapshot() sovereign_db.SnapshotMetadata {
	return sovereign_db.SnapshotMetadata{
		SnapshotID:        uuid.MustParse(fixtureSnapshotID),
		SnapshotType:      "full",
		ProjectionVersion: 1,
		ProjectorBuildRef: fixtureBuildRef,
		SchemaVersion:     fixtureSchemaVer,
		SnapshotAt:        fixtureTime(),
		EventSeqBoundary:  fixtureEventSeq,
		ItemsChecksum:     fixtureItemsSum,
		DigestChecksum:    fixtureDigestSum,
		RecallChecksum:    fixtureRecallSum,
		Status:            "valid",
	}
}

func (f *fakeRepo) ListPartitions(context.Context, string) ([]sovereign_db.PartitionInfo, error) {
	return []sovereign_db.PartitionInfo{{
		Name:       fixtureRetentionPar,
		RangeStart: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		RangeEnd:   time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC),
		RowCount:   1,
		SizeBytes:  1,
	}}, nil
}

func (f *fakeRepo) InsertRetentionLog(context.Context, sovereign_db.RetentionLogEntry) error {
	return nil
}

func (f *fakeRepo) ListRetentionLogs(context.Context, int) ([]sovereign_db.RetentionLogEntry, error) {
	return []sovereign_db.RetentionLogEntry{{
		LogID:           uuid.MustParse(fixtureSnapshotID),
		RunAt:           fixtureTime(),
		Action:          "export",
		TargetTable:     fixtureRetentionTbl,
		TargetPartition: fixtureRetentionPar,
		RowsAffected:    1,
		DryRun:          false,
		Status:          "success",
	}}, nil
}

func (f *fakeRepo) GetStorageStats(context.Context) ([]sovereign_db.TableStorageInfo, error) {
	return []sovereign_db.TableStorageInfo{{
		TableName: fixtureRetentionTbl,
		TotalSize: "128 kB",
		TableSize: "96 kB",
		IndexSize: "32 kB",
		RowCount:  0,
	}}, nil
}

type optionalBearerInterceptor struct {
	inner connect.Interceptor
}

func (i *optionalBearerInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	wrapped := i.inner.WrapUnary(next)
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if req.Header().Get("Authorization") == "" {
			return next(ctx, req)
		}
		return wrapped(ctx, req)
	}
}

func (i *optionalBearerInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

func (i *optionalBearerInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	wrapped := i.inner.WrapStreamingHandler(next)
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		if conn.RequestHeader().Get("Authorization") == "" {
			return next(ctx, conn)
		}
		return wrapped(ctx, conn)
	}
}

// startProviderServer mounts the production Connect-RPC and admin REST
// handlers on one listener. pact-go routes every interaction through a single
// ProviderBaseURL, so both surfaces share the port.
func startProviderServer(t *testing.T, repo *fakeRepo) int {
	t.Helper()

	mux := http.NewServeMux()

	const providerEventToken = "test-sovereign-event-token"
	path, rpcHandler := sovereignv1connect.NewKnowledgeSovereignServiceHandler(
		handler.NewSovereignHandler(repo),
		connect.WithInterceptors(&optionalBearerInterceptor{
			inner: handler.NewEventAuthInterceptor(providerEventToken, true),
		}),
	)
	mux.Handle(path, rpcHandler)

	handler.NewSnapshotHandler(repo, t.TempDir(), fixtureBuildRef, fixtureSchemaVer).RegisterRoutes(mux)
	handler.NewRetentionHandler(repo, t.TempDir()).RegisterRoutes(mux)
	handler.NewStorageHandler(repo).RegisterRoutes(mux)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })

	srv := httpserver.New(httpserver.Config{Handler: mux, ReadHeaderTimeout: 10 * time.Second})
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	return ln.Addr().(*net.TCPAddr).Port
}
