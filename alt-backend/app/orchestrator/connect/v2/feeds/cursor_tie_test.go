package feeds

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
	"alt/domain"
	feedsv2 "alt/gen/proto/alt/feeds/v2"
	"alt/orchestrator/usecase/cached_feed_list_usecase"
	"alt/orchestrator/usecase/resolve_article_usecase"
	"alt/utils/logger"
)

type datasetAllPort struct {
	dataset []*domain.FeedItem
}

func (p *datasetAllPort) FetchFeedsListCursor(_ context.Context, cursor *time.Time, limit int, _ []uuid.UUID) ([]*domain.FeedItem, error) {
	return p.query(cursor, nil, limit), nil
}

func (p *datasetAllPort) FetchFeedsListCursorWithID(_ context.Context, cursor *time.Time, cursorID *uuid.UUID, limit int, _ []uuid.UUID) ([]*domain.FeedItem, error) {
	return p.query(cursor, cursorID, limit), nil
}

func (p *datasetAllPort) query(cursor *time.Time, cursorID *uuid.UUID, limit int) []*domain.FeedItem {
	var out []*domain.FeedItem
	for _, item := range p.dataset {
		switch {
		case cursor == nil:
			out = append(out, item)
		case cursorID == nil:
			if item.PublishedParsed.Before(*cursor) {
				out = append(out, item)
			}
		default:
			if item.PublishedParsed.Before(*cursor) || (item.PublishedParsed.Equal(*cursor) && item.FeedID.String() < cursorID.String()) {
				out = append(out, item)
			}
		}
		if len(out) == limit {
			break
		}
	}
	return out
}

func equalTimestampDataset() ([]*domain.FeedItem, []string) {
	tied := time.Date(2026, time.November, 18, 10, 0, 0, 123456000, time.UTC)
	older := tied.Add(-time.Minute)

	rows := []*domain.FeedItem{
		{FeedID: uuid.MustParse("55555555-5555-5555-5555-555555555555"), Title: "T5", Link: "https://example.com/5", PublishedParsed: tied},
		{FeedID: uuid.MustParse("44444444-4444-4444-4444-444444444444"), Title: "T4", Link: "https://example.com/4", PublishedParsed: tied},
		{FeedID: uuid.MustParse("33333333-3333-3333-3333-333333333333"), Title: "T3", Link: "https://example.com/3", PublishedParsed: tied},
		{FeedID: uuid.MustParse("22222222-2222-2222-2222-222222222222"), Title: "T2", Link: "https://example.com/2", PublishedParsed: tied},
		{FeedID: uuid.MustParse("11111111-1111-1111-1111-111111111111"), Title: "T1", Link: "https://example.com/1", PublishedParsed: tied},
		{FeedID: uuid.MustParse("00000000-0000-0000-0000-000000000001"), Title: "Old", Link: "https://example.com/old", PublishedParsed: older},
	}

	wantIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		wantIDs = append(wantIDs, r.FeedID.String())
	}
	return rows, wantIDs
}

func TestGetUnreadFeeds_CursorTieKeepsEveryRow(t *testing.T) {
	logger.InitLogger()
	rows, wantIDs := equalTimestampDataset()
	port := &datasetUnreadPort{dataset: rows}

	h := NewHandler(FeedHandlerDeps{
		CachedFeedList: cached_feed_list_usecase.NewCachedFeedListUsecase(nil, port, nil),
		ResolveArticle: resolve_article_usecase.New(nil, nil, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
	}, &config.Config{}, slog.Default())
	ctx := createAuthContext()

	var cursor *string
	var gotIDs []string
	for page := 0; page < 10; page++ {
		resp, err := h.GetUnreadFeeds(ctx, connect.NewRequest(&feedsv2.GetUnreadFeedsRequest{
			Limit:  2,
			Cursor: cursor,
		}))
		require.NoError(t, err)
		for _, item := range resp.Msg.GetData() {
			gotIDs = append(gotIDs, item.GetFeedId())
		}
		if !resp.Msg.GetHasMore() {
			break
		}
		require.NotNil(t, resp.Msg.NextCursor)
		cursor = resp.Msg.NextCursor
	}

	assert.Equal(t, wantIDs, gotIDs)
}

func TestGetAllFeeds_CursorTieKeepsEveryRow(t *testing.T) {
	logger.InitLogger()
	rows, wantIDs := equalTimestampDataset()
	port := &datasetAllPort{dataset: rows}

	h := NewHandler(FeedHandlerDeps{
		CachedFeedList: cached_feed_list_usecase.NewCachedFeedListUsecase(nil, nil, port),
		ResolveArticle: resolve_article_usecase.New(nil, nil, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
	}, &config.Config{}, slog.Default())
	ctx := createAuthContext()

	var cursor *string
	var gotIDs []string
	for page := 0; page < 10; page++ {
		resp, err := h.GetAllFeeds(ctx, connect.NewRequest(&feedsv2.GetAllFeedsRequest{
			Limit:  2,
			Cursor: cursor,
		}))
		require.NoError(t, err)
		for _, item := range resp.Msg.GetData() {
			gotIDs = append(gotIDs, item.GetFeedId())
		}
		if !resp.Msg.GetHasMore() {
			break
		}
		require.NotNil(t, resp.Msg.NextCursor)
		cursor = resp.Msg.NextCursor
	}

	assert.Equal(t, wantIDs, gotIDs)
}

func TestFeedCursorParsing(t *testing.T) {
	logger.InitLogger()
	rows, _ := equalTimestampDataset()
	unreadPort := &datasetUnreadPort{dataset: rows}
	allPort := &datasetAllPort{dataset: rows}

	h := NewHandler(FeedHandlerDeps{
		CachedFeedList: cached_feed_list_usecase.NewCachedFeedListUsecase(nil, unreadPort, allPort),
		ResolveArticle: resolve_article_usecase.New(nil, nil, stubAllowFetchPolicy{}, stubAllowSourceUse{}),
	}, &config.Config{}, slog.Default())
	ctx := createAuthContext()

	tests := []struct {
		name    string
		cursor  string
		wantErr bool
	}{
		{
			name:   "composite RFC3339Nano and feed id",
			cursor: "2026-11-18T10:00:00.123456Z|44444444-4444-4444-4444-444444444444",
		},
		{
			name:   "plain RFC3339Nano timestamp",
			cursor: "2026-11-18T10:00:00.123456Z",
		},
		{
			name:   "plain RFC3339 whole-second timestamp",
			cursor: "2026-11-18T10:00:00Z",
		},
		{
			name:    "malformed plain timestamp",
			cursor:  "not-a-timestamp",
			wantErr: true,
		},
		{
			name:    "composite missing id",
			cursor:  "2026-11-18T10:00:00.123456Z|",
			wantErr: true,
		},
		{
			name:    "composite missing timestamp",
			cursor:  "|44444444-4444-4444-4444-444444444444",
			wantErr: true,
		},
		{
			name:    "composite invalid id",
			cursor:  "2026-11-18T10:00:00.123456Z|not-a-uuid",
			wantErr: true,
		},
		{
			name:    "composite invalid timestamp",
			cursor:  "not-a-timestamp|44444444-4444-4444-4444-444444444444",
			wantErr: true,
		},
		{
			name:    "composite extra separator",
			cursor:  "2026-11-18T10:00:00.123456Z|44444444-4444-4444-4444-444444444444|extra",
			wantErr: true,
		},
		{
			name:    "composite nil uuid",
			cursor:  "2026-11-18T10:00:00.123456Z|00000000-0000-0000-0000-000000000000",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		cur := tt.cursor
		t.Run("GetUnreadFeeds/"+tt.name, func(t *testing.T) {
			_, err := h.GetUnreadFeeds(ctx, connect.NewRequest(&feedsv2.GetUnreadFeedsRequest{
				Limit:  2,
				Cursor: &cur,
			}))
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			} else {
				require.NoError(t, err)
			}
		})
		t.Run("GetAllFeeds/"+tt.name, func(t *testing.T) {
			_, err := h.GetAllFeeds(ctx, connect.NewRequest(&feedsv2.GetAllFeedsRequest{
				Limit:  2,
				Cursor: &cur,
			}))
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			} else {
				require.NoError(t, err)
			}
		})
	}
}
