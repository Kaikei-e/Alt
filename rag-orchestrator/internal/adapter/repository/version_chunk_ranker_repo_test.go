package repository

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type rankedChunkFakeRow struct {
	id        uuid.UUID
	versionID uuid.UUID
	ordinal   int
	content   string
	createdAt time.Time
	distance  float32
}

type rankedChunkFakeRows struct {
	pgx.Rows
	items []rankedChunkFakeRow
	idx   int
	err   error
}

func (r *rankedChunkFakeRows) Next() bool {
	if r.idx >= len(r.items) {
		return false
	}
	r.idx++
	return true
}

func (r *rankedChunkFakeRows) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	row := r.items[r.idx-1]
	for _, d := range dest {
		if _, isVec := d.(*pgvector.Vector); isVec {
			panic("embedding column must not be scanned")
		}
	}
	*(dest[0].(*uuid.UUID)) = row.id
	*(dest[1].(*uuid.UUID)) = row.versionID
	*(dest[2].(*int)) = row.ordinal
	*(dest[3].(*string)) = row.content
	*(dest[4].(*time.Time)) = row.createdAt
	*(dest[5].(*float32)) = row.distance
	return nil
}

func (r *rankedChunkFakeRows) Close()     {}
func (r *rankedChunkFakeRows) Err() error { return nil }

func TestVersionChunkRankerRepository_ValidatesInputsWithoutDB(t *testing.T) {
	repo := NewVersionChunkRankerRepository(nil)
	tx := &recordingTx{rows: &rankedChunkFakeRows{}}
	ctx := InjectTx(context.Background(), tx)

	t.Run("requires non-nil version_id", func(t *testing.T) {
		_, err := repo.RankChunksByVersion(ctx, uuid.Nil, []float32{0.1, 0.2})
		require.Error(t, err)
		assert.Equal(t, 0, tx.calls)
	})

	t.Run("requires non-empty query vector", func(t *testing.T) {
		_, err := repo.RankChunksByVersion(ctx, uuid.New(), nil)
		require.Error(t, err)
		assert.Equal(t, 0, tx.calls)
	})
}

func TestVersionChunkRankerRepository_SQLAndScoreMapping(t *testing.T) {
	repo := NewVersionChunkRankerRepository(nil)
	versionID := uuid.New()
	idHigh, idLow := uuid.New(), uuid.New()
	tx := &recordingTx{rows: &rankedChunkFakeRows{
		items: []rankedChunkFakeRow{
			{
				id:        idHigh,
				versionID: versionID,
				ordinal:   53,
				content:   "Article 12 caps the strait transit toll.",
				createdAt: fixedCreatedAt,
				distance:  0.05,
			},
			{
				id:        idLow,
				versionID: versionID,
				ordinal:   2,
				content:   "Routine harbor update.",
				createdAt: fixedCreatedAt,
				distance:  0.40,
			},
		},
	}}
	ctx := InjectTx(context.Background(), tx)

	results, err := repo.RankChunksByVersion(ctx, versionID, []float32{1.0, 0.0})
	require.NoError(t, err)
	assert.Equal(t, 1, tx.calls)
	require.Len(t, tx.queries, 1)

	q := tx.queries[0]
	assert.Contains(t, q, "FROM rag_chunks")
	assert.Contains(t, q, "WHERE version_id = $1")
	assert.Contains(t, q, "embedding IS NOT NULL")
	assert.Contains(t, q, "embedding <=> $2")
	assert.Contains(t, q, "ORDER BY distance ASC, ordinal ASC")

	require.Len(t, tx.args, 1)
	assert.Equal(t, versionID, tx.args[0][0])
	assert.Equal(t, pgvector.NewVector([]float32{1.0, 0.0}), tx.args[0][1])

	require.Len(t, results, 2)
	assert.Equal(t, idHigh, results[0].Chunk.ID)
	assert.Equal(t, 53, results[0].Chunk.Ordinal)
	assert.InDelta(t, 0.95, results[0].Score, 1e-6)
	assert.Equal(t, idLow, results[1].Chunk.ID)
	assert.Equal(t, 2, results[1].Chunk.Ordinal)
	assert.InDelta(t, 0.60, results[1].Score, 1e-6)
}

func TestVersionChunkRankerRepository_ScanErrorPropagates(t *testing.T) {
	repo := NewVersionChunkRankerRepository(nil)
	tx := &recordingTx{rows: &rankedChunkFakeRows{
		items: []rankedChunkFakeRow{{}},
		err:   errScanBoom,
	}}
	ctx := InjectTx(context.Background(), tx)

	results, err := repo.RankChunksByVersion(ctx, uuid.New(), []float32{0.1, 0.2})
	require.ErrorIs(t, err, errScanBoom)
	assert.Nil(t, results)
}
