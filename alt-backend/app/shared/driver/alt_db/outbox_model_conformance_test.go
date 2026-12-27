package alt_db

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/require"
)

// The SQL below is what specs/tla/article-outbox-rag/ArticleOutboxRag.tla describes. No database runs it here.
const (
	modelClaim = `
		SELECT id, event_type, payload, status, created_at
		FROM outbox_events
		WHERE status IN ('PENDING', 'PROCESSING')
		  AND next_attempt_at <= clock_timestamp()
		ORDER BY created_at ASC
		LIMIT $1
		FOR UPDATE SKIP LOCKED`

	modelLease = `
		UPDATE outbox_events
		SET status = 'PROCESSING',
		    next_attempt_at = clock_timestamp() + make_interval(secs => $2::double precision)
		WHERE id = $1
		RETURNING next_attempt_at`

	modelStatusWrite = `
		UPDATE outbox_events
		SET status = $1,
		    processed_at = $2,
		    error_message = $3,
		    next_attempt_at = CASE WHEN $1 = 'PENDING' THEN clock_timestamp() ELSE next_attempt_at END
		WHERE id = $4
		  AND status = 'PROCESSING'
		  AND ($5::timestamptz IS NULL OR next_attempt_at = $5::timestamptz)`

	modelInsert = `INSERT INTO outbox_events (event_type, payload) VALUES ($1, $2)`
)

func newExactMock(t *testing.T) pgxmock.PgxPoolIface {
	t.Helper()
	mock, err := pgxmock.NewPool(pgxmock.QueryMatcherOption(pgxmock.QueryMatcherEqual))
	require.NoError(t, err)
	t.Cleanup(mock.Close)
	return mock
}

// ClaimBatch, Claimable and ClaimOrder in the model.
func TestModelConformance_Claim(t *testing.T) {
	mock := newExactMock(t)
	older, newer := uuid.New(), uuid.New()
	mock.ExpectBegin()
	mock.ExpectQuery(modelClaim).WithArgs(10).
		WillReturnRows(pgxmock.NewRows([]string{"id", "event_type", "payload", "status", "created_at"}).
			AddRow(older, "ARTICLE_UPSERT", []byte(`{}`), "PROCESSING", time.Unix(1, 0)).
			AddRow(newer, "ARTICLE_UPSERT", []byte(`{}`), "PENDING", time.Unix(2, 0)))
	lease := time.Unix(1000, 0)
	for _, id := range []uuid.UUID{older, newer} {
		mock.ExpectQuery(modelLease).WithArgs(id.String(), (15 * time.Minute).Seconds()).
			WillReturnRows(pgxmock.NewRows([]string{"next_attempt_at"}).AddRow(lease))
	}
	mock.ExpectCommit()

	events, err := (&OutboxRepository{pool: mock}).FetchAndLockPendingOutboxEvents(context.Background(), 10)
	require.NoError(t, err)
	require.Len(t, events, 2)
	require.Equal(t, older.String(), events[0].ID)
	require.Equal(t, lease, events[0].LeaseExpiresAt)
	require.NoError(t, mock.ExpectationsWereMet())
}

// WriteStatus in the model: only a PROCESSING row is written, and a release makes it due at once.
func TestModelConformance_StatusWrite(t *testing.T) {
	mock := newExactMock(t)
	lease := time.Unix(1000, 0)
	mock.ExpectExec(modelStatusWrite).WithArgs("PENDING", nil, (*string)(nil), "row", &lease).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))

	require.NoError(t, (&OutboxRepository{pool: mock}).UpdateOutboxEventStatus(context.Background(), "row", lease, "PENDING", nil))
	require.NoError(t, mock.ExpectationsWereMet())
}

// SaveBegins and SaveCommits in the model: the article row is locked before the outbox row exists, and both commit together.
func TestModelConformance_Save(t *testing.T) {
	mock := newExactMock(t)
	text := strings.Repeat("x", 120)
	user := uuid.New()
	mock.ExpectQuery(`SELECT id FROM feeds WHERE website_url = $1`).
		WithArgs("https://example.com/a").WillReturnError(pgx.ErrNoRows)
	mock.ExpectBegin()
	mock.ExpectQuery(upsertArticleQuery).WithArgs("t", text, "https://example.com/a", user, nil, "en").
		WillReturnRows(pgxmock.NewRows([]string{"id", "created"}).AddRow(uuid.New(), false))
	mock.ExpectExec(modelInsert).WithArgs("ARTICLE_UPSERT", pgxmock.AnyArg()).
		WillReturnResult(pgxmock.NewResult("INSERT", 1))
	mock.ExpectCommit()

	_, err := (&ArticleRepository{pool: mock}).SaveArticleForUser(context.Background(), "https://example.com/a", "t", text, user)
	require.NoError(t, err)
	require.NoError(t, mock.ExpectationsWereMet())
}

type savedAtArg struct{ got []time.Time }

func (a *savedAtArg) Match(v any) bool {
	raw, ok := v.(string)
	if !ok {
		return false
	}
	var payload struct {
		UpdatedAt time.Time `json:"updated_at"`
	}
	if json.Unmarshal([]byte(raw), &payload) != nil {
		return false
	}
	a.got = append(a.got, payload.UpdatedAt)
	return true
}

// SavedAt in the model: taken after the upsert returned, so while the row is locked, and exact enough to order two saves.
func TestModelConformance_SavedAt(t *testing.T) {
	const lockWait = 5 * time.Millisecond
	mock := newExactMock(t)
	text := strings.Repeat("x", 120)
	user := uuid.New()
	saved := &savedAtArg{}
	previous := time.Now()
	for range 2 {
		mock.ExpectQuery(`SELECT id FROM feeds WHERE website_url = $1`).
			WithArgs("https://example.com/a").WillReturnError(pgx.ErrNoRows)
		mock.ExpectBegin()
		mock.ExpectQuery(upsertArticleQuery).WithArgs("t", text, "https://example.com/a", user, nil, "en").
			WillDelayFor(lockWait).
			WillReturnRows(pgxmock.NewRows([]string{"id", "created"}).AddRow(uuid.New(), false))
		mock.ExpectExec(modelInsert).WithArgs("ARTICLE_UPSERT", saved).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectCommit()

		_, err := (&ArticleRepository{pool: mock}).SaveArticleForUser(context.Background(), "https://example.com/a", "t", text, user)
		require.NoError(t, err)
		savedAt := saved.got[len(saved.got)-1]
		require.GreaterOrEqual(t, savedAt.Sub(previous), lockWait)
		previous = savedAt
	}
	require.NoError(t, mock.ExpectationsWereMet())
}
