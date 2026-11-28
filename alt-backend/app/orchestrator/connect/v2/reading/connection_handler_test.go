package reading

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
	readingv1 "alt/gen/proto/alt/reading/v1"
	"alt/orchestrator/port/reading_connection_port"
	"alt/orchestrator/port/reading_curation_port"
	"alt/orchestrator/usecase/reading_curation_usecase"
)

const (
	connOriginID = "00000000-0000-4000-8000-0000000000a1"
	connTargetID = "00000000-0000-4000-8000-0000000000b2"
)

type connReadModel struct {
	snap domain.ReadingConnectionsSnapshot
}

func (f connReadModel) ListReadingConnections(context.Context, uuid.UUID, []uuid.UUID, int) (domain.ReadingConnectionsSnapshot, error) {
	return f.snap, nil
}

type connReads struct{}

func (connReads) ListRecentReads(context.Context, uuid.UUID, time.Time, time.Time, int32) ([]domain.ReadingSourceEntry, error) {
	return []domain.ReadingSourceEntry{{ArticleID: uuid.MustParse(connTargetID), FirstReadAt: takeawayNow.Add(-72 * time.Hour), ReadRuleVersion: 1}}, nil
}

type connNoSimilarity struct{}

func (connNoSimilarity) FindSimilarAmong(context.Context, string, string, []string, string) (reading_connection_port.CandidateSimilarityResult, error) {
	panic("similarity must not be called for an evaluated origin")
}

type connTakeaways struct{ rows []domain.ArticleAnnotation }

func (f connTakeaways) ListTakeaways(context.Context, uuid.UUID, reading_curation_port.TakeawayQuery) ([]domain.ArticleAnnotation, error) {
	return f.rows, nil
}

func newConnectionTestHandler(t *testing.T, gate reading_curation_usecase.ConnectionsGate, snap domain.ReadingConnectionsSnapshot) (*Handler, *fakeAppendPort) {
	t.Helper()
	appendPort := &fakeAppendPort{}
	deps := reading_curation_usecase.ConnectionsDeps{Gate: gate, Now: func() time.Time { return takeawayNow }}
	if gate.Enabled {
		deps.Reads = connReads{}
		deps.Connections = connReadModel{snap: snap}
		deps.Similarity = connNoSimilarity{}
		deps.Append = appendPort
		row := takeawayRow(1, domain.StanceInsight, 1)
		row.ArticleID = uuid.MustParse(connTargetID)
		deps.Takeaways = connTakeaways{rows: []domain.ArticleAnnotation{row}}
		deps.Articles = fakeTitleLookup{}
	}
	h, _ := newTakeawayTestHandler(t, &fakeTakeawayStore{})
	h.WithConnectionUsecases(
		reading_curation_usecase.NewListArticleConnectionsUsecase(deps),
		reading_curation_usecase.NewJudgeArticleConnectionUsecase(deps),
	)
	return h, appendPort
}

func enabledGate() reading_curation_usecase.ConnectionsGate {
	return reading_curation_usecase.ConnectionsGate{Enabled: true, Representation: "first_chunk", MinSimilarity: 0.7, ThresholdVersion: 1}
}

func evaluatedSnapshot(judgment string) domain.ReadingConnectionsSnapshot {
	origin, target := uuid.MustParse(connOriginID), uuid.MustParse(connTargetID)
	return domain.ReadingConnectionsSnapshot{
		EvaluatedOriginArticleIDs: []uuid.UUID{origin},
		Connections:               []domain.ReadingConnection{{OriginArticleID: origin, TargetArticleID: target, Rank: 1, Judgment: judgment}},
	}
}

func TestHandler_ConnectionRPCs_RequireAuth(t *testing.T) {
	h, _ := newConnectionTestHandler(t, enabledGate(), evaluatedSnapshot(""))
	_, err := h.ListArticleConnections(context.Background(), connect.NewRequest(&readingv1.ListArticleConnectionsRequest{ArticleId: connOriginID}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	_, err = h.JudgeArticleConnection(context.Background(), connect.NewRequest(&readingv1.JudgeArticleConnectionRequest{}))
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestHandler_ListArticleConnections_MapsConnection(t *testing.T) {
	h, _ := newConnectionTestHandler(t, enabledGate(), evaluatedSnapshot(domain.ConnectionJudgmentConnected))
	resp, err := h.ListArticleConnections(authenticatedContext(t), connect.NewRequest(&readingv1.ListArticleConnectionsRequest{ArticleId: connOriginID}))
	require.NoError(t, err)
	require.Len(t, resp.Msg.GetConnections(), 1)
	c := resp.Msg.GetConnections()[0]
	assert.Equal(t, connTargetID, c.GetTargetArticleId())
	assert.NotEmpty(t, c.GetTitle())
	assert.NotEmpty(t, c.GetUrl())
	assert.Equal(t, readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_CONNECTED, c.GetJudgment())
	assert.Equal(t, takeawayNow.Add(-72*time.Hour), c.GetReadAt().AsTime())
	require.Len(t, c.GetTakeaways(), 1)
}

func TestHandler_ListArticleConnections_DisabledIsEmptySuccess(t *testing.T) {
	h, _ := newConnectionTestHandler(t, reading_curation_usecase.ConnectionsGate{}, domain.ReadingConnectionsSnapshot{})
	resp, err := h.ListArticleConnections(authenticatedContext(t), connect.NewRequest(&readingv1.ListArticleConnectionsRequest{ArticleId: connOriginID}))
	require.NoError(t, err)
	assert.Empty(t, resp.Msg.GetConnections())
}

func TestHandler_ListArticleConnections_BadArticleIDIsInvalidArgument(t *testing.T) {
	h, _ := newConnectionTestHandler(t, enabledGate(), evaluatedSnapshot(""))
	_, err := h.ListArticleConnections(authenticatedContext(t), connect.NewRequest(&readingv1.ListArticleConnectionsRequest{ArticleId: "nope"}))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func judgeReq(judgment readingv1.ConnectionJudgment) *connect.Request[readingv1.JudgeArticleConnectionRequest] {
	return connect.NewRequest(&readingv1.JudgeArticleConnectionRequest{
		OriginArticleId: connOriginID, TargetArticleId: connTargetID, Judgment: judgment, ClientEventId: uuid.NewString(),
	})
}

func TestHandler_JudgeArticleConnection(t *testing.T) {
	h, appendPort := newConnectionTestHandler(t, enabledGate(), evaluatedSnapshot(""))
	_, err := h.JudgeArticleConnection(authenticatedContext(t), judgeReq(readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_NOT_CONNECTED))
	require.NoError(t, err)
	require.Len(t, appendPort.events, 1)
	assert.Equal(t, domain.EventReadingConnectionJudged, appendPort.events[0].EventType)

	_, err = h.JudgeArticleConnection(authenticatedContext(t), judgeReq(readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_UNSPECIFIED))
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestHandler_JudgeArticleConnection_EmptyReadModelSucceedsAndDisabledIsFailedPrecondition(t *testing.T) {
	h, appendPort := newConnectionTestHandler(t, enabledGate(), domain.ReadingConnectionsSnapshot{})
	_, err := h.JudgeArticleConnection(authenticatedContext(t), judgeReq(readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_CONNECTED))
	require.NoError(t, err)
	assert.Len(t, appendPort.events, 1)

	h, _ = newConnectionTestHandler(t, reading_curation_usecase.ConnectionsGate{}, domain.ReadingConnectionsSnapshot{})
	_, err = h.JudgeArticleConnection(authenticatedContext(t), judgeReq(readingv1.ConnectionJudgment_CONNECTION_JUDGMENT_CONNECTED))
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestHandler_ConnectionUsecasesMissingPanics(t *testing.T) {
	h := newThemeTestHandler(&fakeAppendPort{}, &fakeListThemesPort{}, &fakeGetThemePort{})
	assert.Panics(t, func() { h.WithConnectionUsecases(nil, nil) })
}
