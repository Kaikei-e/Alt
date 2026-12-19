package alt_db

import (
	"context"
	"net/url"
	"testing"

	"github.com/google/uuid"
	pgxmock "github.com/pashagolub/pgxmock/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFetchFeedSummaryForUser_RejectsMissingUser(t *testing.T) {
	feedURL, err := url.Parse("https://example.com/a")
	require.NoError(t, err)

	nilUUID := uuid.Nil
	tests := []struct {
		name   string
		userID *uuid.UUID
	}{
		{name: "nil pointer", userID: nil},
		{name: "nil uuid", userID: &nilUUID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock, err := pgxmock.NewPool()
			require.NoError(t, err)
			defer mock.Close()

			repo := &FeedRepository{pool: mock}
			summary, err := repo.FetchFeedSummaryForUser(context.Background(), feedURL, tt.userID)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "user id")
			assert.Nil(t, summary)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestFetchArticleSummaryByArticleIDForUser_RejectsMissingUser(t *testing.T) {
	nilUUID := uuid.Nil
	tests := []struct {
		name   string
		userID *uuid.UUID
	}{
		{name: "nil pointer", userID: nil},
		{name: "nil uuid", userID: &nilUUID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock, err := pgxmock.NewPool()
			require.NoError(t, err)
			defer mock.Close()

			repo := &FeedRepository{pool: mock}
			summary, err := repo.FetchArticleSummaryByArticleIDForUser(context.Background(), "22222222-2222-4222-8222-222222222222", tt.userID)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "user id")
			assert.Nil(t, summary)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
