package retrieval

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rag-orchestrator/internal/domain"
)

type unavailableLLM struct{ domain.LLMClient }

func (unavailableLLM) Generate(context.Context, string, int) (*domain.LLMResponse, error) {
	return nil, errors.New("model unavailable")
}

type unavailableExpander struct{ domain.QueryExpander }

func (unavailableExpander) ExpandQuery(context.Context, string, int, int) ([]string, error) {
	return nil, errors.New("model unavailable")
}

// Search goes on without the extra queries, so the log is the only sign of the failure.
func TestExpandQueries_FailedExpansionIsReported(t *testing.T) {
	for name, expander := range map[string]domain.QueryExpander{
		"through the expander":     unavailableExpander{},
		"directly through the LLM": nil,
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			sc := &StageContext{RetrievalID: "r1", Query: "solar panel recycling"}

			err := ExpandQueries(context.Background(), sc, expander, unavailableLLM{}, nil, stubOriginalEncoder{}, slog.New(slog.NewTextHandler(&logs, nil)))

			require.NoError(t, err)
			assert.Empty(t, sc.ExpandedQueries)
			assert.NotEmpty(t, sc.OriginalEmbedding)
			assert.Contains(t, logs.String(), "expansion_failed")
			assert.Contains(t, logs.String(), "model unavailable")
		})
	}
}
