package utils

import (
	"fmt"
	"net/url"
	"strings"
)

// itemNoiseParams are the parameters that never tell two feed items apart. They stay out of
// trackingParams because a feed source may select its content with them (`hl` does).
var itemNoiseParams = map[string]bool{
	"at_medium":   true,
	"at_campaign": true,
	"hl":          true,
}

// NormalizeURL gives a feed item's URL the form it is stored and looked up under.
//
// Modifications applied:
//   - Removes tracking parameters; every other parameter keeps its order and spelling
//   - Removes URL fragments (#anchor)
//   - Removes trailing slashes, except the root "/" in front of a query
//
// Example:
//
//	input:  "https://example.com/article/?utm_source=rss&p=12#section"
//	output: "https://example.com/article?p=12"
func NormalizeURL(rawURL string) (string, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}

	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme: %q", parsedURL.Scheme)
	}
	if parsedURL.Host == "" {
		return "", fmt.Errorf("URL host cannot be empty")
	}

	parsedURL.RawQuery = stripItemNoise(parsedURL.RawQuery)

	// Remove fragment
	parsedURL.Fragment = ""

	parsedURL.Path = strings.TrimRight(parsedURL.Path, "/")
	if parsedURL.Path == "" && parsedURL.RawQuery != "" {
		parsedURL.Path = "/"
	}

	return parsedURL.String(), nil
}

func stripItemNoise(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	kept := make([]string, 0, strings.Count(rawQuery, "&")+1)
	for pair := range strings.SplitSeq(rawQuery, "&") {
		name, value, _ := strings.Cut(pair, "=")
		if pair == "" || isItemNoise(strings.ToLower(name), strings.ToLower(value)) {
			continue
		}
		kept = append(kept, pair)
	}
	return strings.Join(kept, "&")
}

func isItemNoise(name, value string) bool {
	if trackingParams[name] || itemNoiseParams[name] {
		return true
	}
	return (name == "source" || name == "src") && strings.HasPrefix(value, "rss")
}

// URLsEqual compares two normalized URLs with case-insensitive percent-encoding.
// This handles the issue where Go's url.Parse() may capitalize percent-encoding
// (e.g., %e3 becomes %E3), causing comparison failures with URLs stored in lowercase.
//
// Example:
//
//	url1: "https://example.com/path%e3%81%82"
//	url2: "https://example.com/path%E3%81%82"
//	result: true (they represent the same URL)
func URLsEqual(url1, url2 string) bool {
	// Convert both URLs to lowercase for case-insensitive comparison
	// This handles percent-encoding case differences (%e3 vs %E3)
	return strings.EqualFold(url1, url2)
}
