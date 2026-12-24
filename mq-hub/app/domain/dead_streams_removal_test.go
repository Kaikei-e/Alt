package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDeadStreamsRejectedByRegistry(t *testing.T) {
	deadStreams := []StreamKey{
		StreamKey("alt:events:summaries"),
		StreamKey("alt:events:index"),
	}

	all := AllStreamKeys()
	for _, dead := range deadStreams {
		assert.False(t, dead.IsValid(), "dead stream %s must not be valid in the registry", dead)
		assert.NotContains(t, all, dead, "dead stream %s must not appear in AllStreamKeys()", dead)
	}

	wantCanonical := []StreamKey{
		StreamKeyArticles,
		StreamKeyTags,
		StreamKeyArticlesDLQ,
		StreamKey("alt:events:tags:dlq"),
	}
	assert.Equal(t, wantCanonical, all,
		"AllStreamKeys() must contain only the 4 live/DLQ streams (articles, tags, articles:dlq, tags:dlq)")
}
