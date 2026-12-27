package domain

import (
	"time"

	"github.com/google/uuid"
)

type RSSFeed struct {
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	Link          string            `json:"link"`
	FeedLink      string            `json:"feedLink"`
	Links         []string          `json:"links"`
	Updated       string            `json:"updated"`
	UpdatedParsed time.Time         `json:"updatedParsed"`
	Language      string            `json:"language"`
	Image         RSSFeedImage      `json:"image"`
	Generator     string            `json:"generator"`
	Extensions    RSSFeedExtensions `json:"extensions"`
	Items         []FeedItem        `json:"items"`
	FeedType      string            `json:"feedType"`
	FeedVersion   string            `json:"feedVersion"`
}

type RSSFeedExtensions struct {
	Atom Atom `json:"atom"`
}

type Atom struct {
	Link []Link `json:"link"`
}

type Link struct {
	Name     string   `json:"name"`
	Value    string   `json:"value"`
	Attrs    Attrs    `json:"attrs"`
	Children Children `json:"children"`
}

type Attrs struct {
	Href string `json:"href"`
	Rel  string `json:"rel"`
	Type string `json:"type"`
}

type Children struct {
}

type RSSFeedImage struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

type FeedItem struct {
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	Link            string    `json:"link"`
	Links           []string  `json:"links"`
	Published       string    `json:"published"`
	PublishedParsed time.Time `json:"publishedParsed"`
	Author          Author    `json:"author"`
	Authors         []Author  `json:"authors"`
	// FeedID is the UUID of the feed in the feeds table (set for cached feed entries).
	FeedID uuid.UUID `json:"-"`
	// ArticleID is the ID of the corresponding article in the articles table.
	// Empty string if no article exists for this feed item.
	ArticleID string `json:"articleId,omitempty"`
	// IsRead indicates whether this feed has been read by the current user.
	IsRead bool `json:"isRead,omitempty"`
	// FeedLinkID is the feed_links.id for the RSS source this item belongs to.
	FeedLinkID *string `json:"feedLinkId,omitempty"`
	// OgImageURL is the image URL extracted from RSS Item.Image / Enclosures / media extensions.
	OgImageURL string `json:"ogImageUrl,omitempty"`
	// OgImageProxyURL is the HMAC-signed proxy URL for the OGP image (populated at response time).
	OgImageProxyURL string `json:"ogImageProxyUrl,omitempty"`
	// Tags are the article's tags. Only search results carry them.
	Tags []string `json:"tags,omitempty"`
	// CursorAt is the sort-key timestamp used to derive next_cursor when a list is ordered by a column other than feeds.created_at.
	CursorAt time.Time `json:"-"`
	// DailyRank is the 1-based rank of this item within its feed and UTC day (created_at ASC, id ASC).
	DailyRank *int `json:"-"`
	// DailyCap is the user's configured daily cap for this feed link, if any.
	DailyCap *int `json:"-"`
}

type Author struct {
	Name string `json:"name"`
}

type DcEXT struct {
	Creator []string `json:"creator"`
}

type Enclosure struct {
	URL    string `json:"url"`
	Length string `json:"length"`
	Type   Type   `json:"type"`
}

type ItemExtensions struct {
	Dc Dc `json:"dc"`
}

type Dc struct {
	Creator []CreatorElement `json:"creator"`
}

type CreatorElement struct {
	Name     Name     `json:"name"`
	Value    string   `json:"value"`
	Attrs    Children `json:"attrs"`
	Children Children `json:"children"`
}

type ItemImage struct {
	URL string `json:"url"`
}

type Type string

const (
	ImagePNG Type = "image/png"
)

type Name string

const (
	Creator Name = "creator"
)

type SearchArticleHit struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Tags    []string `json:"tags"`
	// PublishedAt is zero when the index does not know the date.
	PublishedAt time.Time `json:"published_at,omitzero"`
}

type SearchIndexerArticleHit struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Tags    []string `json:"tags"`
	// PublishedAt is zero when the index does not know the date.
	PublishedAt time.Time `json:"published_at,omitzero"`
}
