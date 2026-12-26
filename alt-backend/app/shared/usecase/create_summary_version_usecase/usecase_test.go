package create_summary_version_usecase

import (
	"alt/domain"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubSummaryPort struct {
	created []domain.SummaryVersion
	err     error
}

func (s *stubSummaryPort) CreateSummaryVersion(_ context.Context, sv domain.SummaryVersion) error {
	if s.err != nil {
		return s.err
	}
	s.created = append(s.created, sv)
	return nil
}

func TestExecute_WritesTheVersionWithAnIDAndATime(t *testing.T) {
	articleID, userID := uuid.New(), uuid.New()
	port := &stubSummaryPort{}
	before := time.Now()

	err := NewCreateSummaryVersionUsecase(port).Execute(t.Context(), domain.SummaryVersion{
		ArticleID:   articleID,
		UserID:      userID,
		Model:       "example-model",
		SummaryText: "Example summary.",
	})

	require.NoError(t, err)
	require.Len(t, port.created, 1)
	sv := port.created[0]
	assert.NotEqual(t, uuid.Nil, sv.SummaryVersionID)
	assert.False(t, sv.GeneratedAt.Before(before))
	assert.Equal(t, articleID, sv.ArticleID)
	assert.Equal(t, userID, sv.UserID)
	assert.Equal(t, "Example summary.", sv.SummaryText)
}

func TestExecute_Rejects(t *testing.T) {
	down := errors.New("data hub unavailable")
	tests := []struct {
		name string
		sv   domain.SummaryVersion
		port *stubSummaryPort
		want string
	}{
		{"a version without an article", domain.SummaryVersion{SummaryText: "text"}, &stubSummaryPort{}, "article_id is required"},
		{"a version without a text", domain.SummaryVersion{ArticleID: uuid.New()}, &stubSummaryPort{}, "summary_text is required"},
		{"a failed write", domain.SummaryVersion{ArticleID: uuid.New(), SummaryText: "text"}, &stubSummaryPort{err: down}, "data hub unavailable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := NewCreateSummaryVersionUsecase(tt.port).Execute(t.Context(), tt.sv)
			require.ErrorContains(t, err, tt.want)
			assert.Empty(t, tt.port.created)
		})
	}
}

func TestNewCreateSummaryVersionUsecase_PanicsWithoutAPort(t *testing.T) {
	assert.Panics(t, func() { NewCreateSummaryVersionUsecase(nil) })
}
