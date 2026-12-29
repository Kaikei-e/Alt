package alt_db

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// InternalArticleContent represents article content for the internal API.
type InternalArticleContent struct {
	ID      string
	Title   string
	Content string
	URL     string
	UserID  string
	// CreatedAt, PublishedAt and FeedPubDate are the inputs of domain.SourcePublishedAt, as on InternalArticleWithTags.
	CreatedAt   time.Time
	PublishedAt *time.Time
	FeedPubDate *time.Time
}

// GetArticleContent retrieves article content by ID for summarization.
func (r *ArticleRepository) GetArticleContent(ctx context.Context, articleID string) (*InternalArticleContent, error) {
	if r.pool == nil {
		return nil, errors.New("database connection not available")
	}

	query := `
		SELECT a.id, a.title, a.content, a.url, a.user_id, a.created_at, a.published_at, f.pub_date
		FROM articles a
		LEFT JOIN feeds f ON f.id = a.feed_id
		WHERE a.id = $1 AND a.deleted_at IS NULL
	`

	var article InternalArticleContent
	err := r.pool.QueryRow(ctx, query, articleID).Scan(
		&article.ID, &article.Title, &article.Content, &article.URL, &article.UserID,
		&article.CreatedAt, &article.PublishedAt, &article.FeedPubDate,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	return &article, nil
}
