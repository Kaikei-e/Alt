package usecase

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"mq-hub/domain"
)

func TestTrimStreamsUsecase_ExcludesDeadStreamsAndCoversTagsDLQ(t *testing.T) {
	// Periodic XTRIM must skip retired streams (alt:events:summaries, alt:events:index)
	// and cover alt:events:tags:dlq, which tag-generator writes to on tags-stream
	// poison messages (ADR-001087).
	trimmer := &stubTrimmer{deleted: map[domain.StreamKey]int64{}}

	_, err := NewTrimStreamsUsecase(trimmer, 50000).Execute(context.Background())

	require.NoError(t, err)
	assert.NotContains(t, trimmer.calls, domain.StreamKey("alt:events:summaries"))
	assert.NotContains(t, trimmer.calls, domain.StreamKey("alt:events:index"))
	assert.Contains(t, trimmer.calls, domain.StreamKey("alt:events:articles:dlq"))
	assert.Contains(t, trimmer.calls, domain.StreamKey("alt:events:tags:dlq"))
}
