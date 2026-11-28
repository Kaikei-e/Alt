package reading_connections_read_gateway

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/domain"
	"alt/shared/driver/sovereign_client"
)

type fakeClient struct {
	res        sovereign_client.ReadingConnectionsResult
	lastThresh int32
	reads      []domain.ReadingSourceEntry
	lastLimit  int32
	lastNewest bool
}

func (f *fakeClient) ListReadingConnections(_ context.Context, _ uuid.UUID, _ []uuid.UUID, v int32) (sovereign_client.ReadingConnectionsResult, error) {
	f.lastThresh = v
	return f.res, nil
}

func (f *fakeClient) ListRecentReadingSources(_ context.Context, _ uuid.UUID, _, _ time.Time, limit int32, newest bool) ([]domain.ReadingSourceEntry, error) {
	f.lastLimit, f.lastNewest = limit, newest
	return f.reads, nil
}

func TestGateway_ListReadingConnections_MapsRows(t *testing.T) {
	o, tg := uuid.New(), uuid.New()
	judged := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	f := &fakeClient{res: sovereign_client.ReadingConnectionsResult{
		Connections: []sovereign_client.ReadingConnectionRow{{
			OriginArticleID: o, TargetArticleID: tg, ThresholdVersion: 2, Similarity: 0.9,
			Representation: "first_chunk", Rank: 1, Judgment: "not_connected", JudgedAt: &judged,
		}},
		EvaluatedOriginArticleIDs: []uuid.UUID{o},
	}}
	g := NewGateway(f)
	snap, err := g.ListReadingConnections(context.Background(), uuid.New(), []uuid.UUID{o}, 2)
	require.NoError(t, err)
	require.Len(t, snap.Connections, 1)
	c := snap.Connections[0]
	assert.Equal(t, tg, c.TargetArticleID)
	assert.Equal(t, domain.ConnectionJudgmentNotConnected, c.Judgment)
	assert.Equal(t, &judged, c.JudgedAt)
	assert.Equal(t, []uuid.UUID{o}, snap.EvaluatedOriginArticleIDs)
	assert.Equal(t, int32(2), f.lastThresh)
}

func TestGateway_ListRecentReads_NewestFirstWithLimit(t *testing.T) {
	f := &fakeClient{}
	g := NewGateway(f)
	_, err := g.ListRecentReads(context.Background(), uuid.New(), time.Now(), time.Now(), 50)
	require.NoError(t, err)
	assert.Equal(t, int32(50), f.lastLimit)
	assert.True(t, f.lastNewest)
}
