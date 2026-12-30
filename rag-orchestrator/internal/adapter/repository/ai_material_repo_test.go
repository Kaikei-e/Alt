package repository

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingExecTx struct {
	pgx.Tx
	execQuery string
	execArgs  []interface{}
	rows      pgx.Rows
	querySQL  string
	queryArgs []interface{}
	calls     int
}

func (f *recordingExecTx) Exec(_ context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	f.calls++
	f.execQuery = sql
	f.execArgs = args
	return pgconn.NewCommandTag("UPDATE 2"), nil
}

func (f *recordingExecTx) Query(_ context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	f.calls++
	f.querySQL = sql
	f.queryArgs = args
	return f.rows, nil
}

type allowedArticleRows struct {
	pgx.Rows
	ids []string
	i   int
}

func (r *allowedArticleRows) Next() bool {
	if r.i >= len(r.ids) {
		return false
	}
	r.i++
	return true
}

func (r *allowedArticleRows) Scan(dest ...any) error {
	*dest[0].(*string) = r.ids[r.i-1]
	return nil
}

func (r *allowedArticleRows) Close()     {}
func (r *allowedArticleRows) Err() error { return nil }

func TestAIMaterialRepository_SyncAIMaterialHosts_SQL(t *testing.T) {
	repo := NewAIMaterialRepository(nil)
	tx := &recordingExecTx{}
	ctx := InjectTx(context.Background(), tx)

	changed, err := repo.SyncAIMaterialHosts(ctx, []string{"example.com", "news.example.org"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), changed)
	assert.Equal(t, 1, tx.calls)
	assert.Contains(t, tx.execQuery, "substring(lower(v.url) from '^[a-z][a-z0-9+.-]*://(?:[^/?#@]*@)?([^/?#:]+)')")
	assert.Contains(t, tx.execQuery, "IS DISTINCT FROM")
	require.Len(t, tx.execArgs, 1)
	assert.Equal(t, []string{"example.com", "news.example.org"}, tx.execArgs[0])
}

func TestAIMaterialRepository_FilterAIMaterialArticleIDs(t *testing.T) {
	repo := NewAIMaterialRepository(nil)
	uid := uuid.New()

	t.Run("rejects nil user id", func(t *testing.T) {
		_, err := repo.FilterAIMaterialArticleIDs(context.Background(), []string{"a1"}, uuid.Nil)
		require.Error(t, err)
	})

	t.Run("empty list skips query", func(t *testing.T) {
		tx := &recordingExecTx{}
		got, err := repo.FilterAIMaterialArticleIDs(InjectTx(context.Background(), tx), nil, uid)
		require.NoError(t, err)
		assert.Empty(t, got)
		assert.Equal(t, 0, tx.calls)
	})

	t.Run("single query returns allowed map", func(t *testing.T) {
		tx := &recordingExecTx{rows: &allowedArticleRows{ids: []string{"a1", "a3"}}}
		got, err := repo.FilterAIMaterialArticleIDs(InjectTx(context.Background(), tx), []string{"a1", "a2", "a3"}, uid)
		require.NoError(t, err)
		assert.Equal(t, 1, tx.calls)
		assert.Contains(t, tx.querySQL, "d.ai_material")
		assert.Contains(t, tx.querySQL, "d.user_id = $2")
		assert.Equal(t, map[string]bool{"a1": true, "a3": true}, got)
	})
}
