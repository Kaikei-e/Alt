package alt_db

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchFeedLinkIDByURL_Found(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &FeedRepository{pool: mock}
	feedURL := "https://example.com/feed.xml"
	wantID := uuid.NewString()

	mock.ExpectQuery(regexp.QuoteMeta("SELECT id FROM feed_links WHERE url = $1")).
		WithArgs(feedURL).
		WillReturnRows(pgxmock.NewRows([]string{"id"}).AddRow(wantID))

	gotID, err := repo.FetchFeedLinkIDByURL(context.Background(), feedURL)
	require.NoError(t, err)
	require.NotNil(t, gotID)
	assert.Equal(t, wantID, *gotID)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchFeedLinkIDByURL_ErrNoRowsReturnsNilNil(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &FeedRepository{pool: mock}
	feedURL := "https://example.com/missing.xml"

	mock.ExpectQuery(regexp.QuoteMeta("SELECT id FROM feed_links WHERE url = $1")).
		WithArgs(feedURL).
		WillReturnError(pgx.ErrNoRows)
	mock.ExpectQuery("SELECT id, url FROM feed_links").
		WithArgs(feedURL).
		WillReturnRows(pgxmock.NewRows([]string{"id", "url"}))

	gotID, err := repo.FetchFeedLinkIDByURL(context.Background(), feedURL)
	require.NoError(t, err)
	assert.Nil(t, gotID)
	require.NoError(t, mock.ExpectationsWereMet())
}

// Registration stores StripTrackingParams(url), and rows older than that rule kept what the
// reader typed, so a lookup has to accept both spellings of the same source.
func TestFetchFeedLinkIDByURL_MatchesTheStoredSpelling(t *testing.T) {
	wantID := uuid.NewString()
	otherID := uuid.NewString()

	tests := []struct {
		name   string
		asked  string
		path   string
		stored [][2]string
		want   *string
	}{
		{
			name:   "trailing slash dropped when stored",
			asked:  "https://example.com/feed/",
			path:   "https://example.com/feed",
			stored: [][2]string{{wantID, "https://example.com/feed"}},
			want:   &wantID,
		},
		{
			name:   "trailing slash kept by an older row",
			asked:  "https://example.com/feed",
			path:   "https://example.com/feed",
			stored: [][2]string{{wantID, "https://example.com/feed/"}},
			want:   &wantID,
		},
		{
			name:   "tracking parameters dropped when stored",
			asked:  "https://example.com/feed?utm_source=x",
			path:   "https://example.com/feed",
			stored: [][2]string{{wantID, "https://example.com/feed"}},
			want:   &wantID,
		},
		{
			name:  "a content parameter picks its own source",
			asked: "https://example.com/feed?hl=ja&gl=JP&utm_medium=x",
			path:  "https://example.com/feed",
			stored: [][2]string{
				{otherID, "https://example.com/feed"},
				{wantID, "https://example.com/feed?gl=JP&hl=ja"},
			},
			want: &wantID,
		},
		{
			name:   "a different content parameter is a different source",
			asked:  "https://example.com/feed?tag=go",
			path:   "https://example.com/feed",
			stored: [][2]string{{otherID, "https://example.com/feed?tag=rust"}},
			want:   nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock, err := pgxmock.NewPool()
			require.NoError(t, err)
			defer mock.Close()

			mock.ExpectQuery(regexp.QuoteMeta("SELECT id FROM feed_links WHERE url = $1")).
				WithArgs(tt.asked).
				WillReturnError(pgx.ErrNoRows)
			rows := pgxmock.NewRows([]string{"id", "url"})
			for _, row := range tt.stored {
				rows.AddRow(row[0], row[1])
			}
			mock.ExpectQuery("SELECT id, url FROM feed_links").WithArgs(tt.path).WillReturnRows(rows)

			got, err := (&FeedRepository{pool: mock}).FetchFeedLinkIDByURL(context.Background(), tt.asked)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestFetchFeedLinkIDByURL_QueryErrorPropagated(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &FeedRepository{pool: mock}
	feedURL := "https://example.com/feed.xml"
	dbErr := errors.New("conn busy")

	mock.ExpectQuery(regexp.QuoteMeta("SELECT id FROM feed_links WHERE url = $1")).
		WithArgs(feedURL).
		WillReturnError(dbErr)

	gotID, err := repo.FetchFeedLinkIDByURL(context.Background(), feedURL)
	require.Error(t, err)
	require.ErrorIs(t, err, dbErr)
	assert.Nil(t, gotID)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchFeedLinksWithAvailability_AllWithAvailability(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &FeedRepository{pool: mock}

	id1 := uuid.New()
	id2 := uuid.New()
	now := time.Now()
	reason := "connection timeout"

	rows := pgxmock.NewRows([]string{
		"id", "url", "is_active", "consecutive_failures", "last_failure_at", "last_failure_reason",
	}).
		AddRow(id1, "https://example.com/feed.xml", boolPtr(true), intPtr(0), nil, nil).
		AddRow(id2, "https://blog.example.org/rss", boolPtr(true), intPtr(3), &now, &reason)

	mock.ExpectQuery(regexp.QuoteMeta(
		`SELECT fl.id, fl.url, fla.is_active, fla.consecutive_failures, fla.last_failure_at, fla.last_failure_reason FROM feed_links fl LEFT JOIN feed_link_availability fla ON fl.id = fla.feed_link_id ORDER BY fl.url ASC`)).
		WillReturnRows(rows)

	links, err := repo.FetchFeedLinksWithAvailability(context.Background())
	require.NoError(t, err)
	assert.Len(t, links, 2)

	assert.Equal(t, id1, links[0].ID)
	assert.Equal(t, "https://example.com/feed.xml", links[0].URL)
	require.NotNil(t, links[0].Availability)
	assert.True(t, links[0].Availability.IsActive)
	assert.Equal(t, 0, links[0].Availability.ConsecutiveFailures)

	assert.Equal(t, id2, links[1].ID)
	require.NotNil(t, links[1].Availability)
	assert.True(t, links[1].Availability.IsActive)
	assert.Equal(t, 3, links[1].Availability.ConsecutiveFailures)
	assert.Equal(t, &reason, links[1].Availability.LastFailureReason)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchFeedLinksWithAvailability_WithNullAvailability(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &FeedRepository{pool: mock}

	id1 := uuid.New()

	rows := pgxmock.NewRows([]string{
		"id", "url", "is_active", "consecutive_failures", "last_failure_at", "last_failure_reason",
	}).
		AddRow(id1, "https://example.com/feed.xml", nil, nil, nil, nil)

	mock.ExpectQuery(regexp.QuoteMeta(
		`SELECT fl.id, fl.url, fla.is_active, fla.consecutive_failures, fla.last_failure_at, fla.last_failure_reason FROM feed_links fl LEFT JOIN feed_link_availability fla ON fl.id = fla.feed_link_id ORDER BY fl.url ASC`)).
		WillReturnRows(rows)

	links, err := repo.FetchFeedLinksWithAvailability(context.Background())
	require.NoError(t, err)
	assert.Len(t, links, 1)

	assert.Equal(t, id1, links[0].ID)
	assert.Nil(t, links[0].Availability)

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFetchFeedLinksWithAvailability_QueryError(t *testing.T) {
	mock, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer mock.Close()

	repo := &FeedRepository{pool: mock}

	mock.ExpectQuery(regexp.QuoteMeta(
		`SELECT fl.id, fl.url, fla.is_active, fla.consecutive_failures, fla.last_failure_at, fla.last_failure_reason FROM feed_links fl LEFT JOIN feed_link_availability fla ON fl.id = fla.feed_link_id ORDER BY fl.url ASC`)).
		WillReturnError(errors.New("db connection error"))

	links, err := repo.FetchFeedLinksWithAvailability(context.Background())
	require.Error(t, err)
	assert.Nil(t, links)

	require.NoError(t, mock.ExpectationsWereMet())
}

func boolPtr(b bool) *bool { return &b }
func intPtr(i int) *int    { return &i }
