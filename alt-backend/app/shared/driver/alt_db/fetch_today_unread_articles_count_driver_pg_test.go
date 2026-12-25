//go:build integration

package alt_db

import (
	"testing"
	"time"

	"alt/test_utils/pgtest"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type feedShelf struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (s feedShelf) exec(sql string, args ...any) {
	s.t.Helper()
	_, err := s.pool.Exec(s.t.Context(), sql, args...)
	require.NoError(s.t, err)
}

func (s feedShelf) subscription(users ...uuid.UUID) uuid.UUID {
	s.t.Helper()
	link := uuid.New()
	s.exec(`INSERT INTO feed_links (id, url) VALUES ($1, $2)`, link, "https://example.com/feed/"+link.String())
	for _, user := range users {
		s.exec(`INSERT INTO user_feed_subscriptions (user_id, feed_link_id) VALUES ($1, $2)`, user, link)
	}
	return link
}

func (s feedShelf) arrives(link uuid.UUID, at time.Time) uuid.UUID {
	s.t.Helper()
	id := uuid.New()
	s.exec(`INSERT INTO feeds (id, title, description, website_url, pub_date, created_at, feed_link_id)
		VALUES ($1, 'Example headline', '', $2, $3, $3, $4)`, id, "https://example.com/item/"+id.String(), at, link)
	return id
}

func (s feedShelf) marks(user, feed uuid.UUID, isRead bool) {
	s.t.Helper()
	s.exec(`INSERT INTO read_status (feed_id, user_id, is_read) VALUES ($1, $2, $3)`, feed, user, isRead)
}

// The morning notification announces this number and the reader looks for the
// articles in the unread list, so the two have to describe the same set.
func TestFetchTodayUnreadArticlesCountForUserPG_CountsTheDaysUnreadList(t *testing.T) {
	logger.InitLogger()
	pool := pgtest.NewDB(t)
	shelf := feedShelf{t: t, pool: pool}
	repo := NewArticleRepository(pool)

	reader, other := uuid.New(), uuid.New()
	shared := shelf.subscription(reader, other)
	othersOnly := shelf.subscription(other)

	day := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	shelf.arrives(shared, day.Add(-time.Second))
	shelf.arrives(shared, day)
	markedUnread := shelf.arrives(shared, day.Add(8*time.Hour))
	readByOther := shelf.arrives(shared, day.Add(12*time.Hour))
	readByReader := shelf.arrives(shared, day.Add(13*time.Hour))
	shelf.arrives(othersOnly, day.Add(9*time.Hour))
	shelf.marks(reader, markedUnread, false)
	shelf.marks(other, readByOther, true)
	shelf.marks(reader, readByReader, true)

	for _, tt := range []struct {
		name  string
		user  uuid.UUID
		since time.Time
		want  int
	}{
		{name: "the reader's own unread of the day", user: reader, since: day, want: 3},
		{name: "another subscriber's own unread of the day", user: other, since: day, want: 4},
		{name: "a day nothing arrived", user: reader, since: day.Add(24 * time.Hour), want: 0},
		{name: "a user with no subscriptions", user: uuid.New(), since: day, want: 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.FetchTodayUnreadArticlesCountForUser(t.Context(), tt.user, tt.since)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)

			listed, err := NewFeedRepository(pool).FetchUnreadFeedsListCursorForUser(t.Context(), tt.user, nil, nil, 100, nil)
			require.NoError(t, err)
			inDay := 0
			for _, feed := range listed {
				if !feed.CreatedAt.Before(tt.since) {
					inDay++
				}
			}
			require.Equal(t, inDay, got, "the count and the unread list disagree")
		})
	}
}
