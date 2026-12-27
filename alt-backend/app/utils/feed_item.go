package utils

import (
	"net/url"
	"strings"
)

// FeedItemURL returns an item's link, or its guid when the feed publishes the permalink only there.
func FeedItemURL(link, guid string) string {
	if link = strings.TrimSpace(link); link != "" {
		return link
	}
	guid = strings.TrimSpace(guid)
	if u, err := url.Parse(guid); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return guid
	}
	return ""
}

// StorableText drops what a protobuf string (invalid UTF-8) or PostgreSQL text (NUL) refuses.
func StorableText(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
}
