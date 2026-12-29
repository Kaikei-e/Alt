package altdb

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	datahubv1 "alt/gen/proto/services/datahub/v1"
	"alt/gen/proto/services/datahub/v1/datahubv1connect"

	"rag-orchestrator/internal/domain"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var _ domain.PublicationDates = (*DataHubPublicationDatesClient)(nil)

type stubArticleByIDClient struct {
	datahubv1connect.DataHubServiceClient

	mu       sync.Mutex
	asked    []string
	articles map[string]*datahubv1.ArticleWithTags
	errs     map[string]error
}

func (s *stubArticleByIDClient) GetArticleByID(
	_ context.Context,
	req *connect.Request[datahubv1.GetArticleByIDRequest],
) (*connect.Response[datahubv1.GetArticleByIDResponse], error) {
	id := req.Msg.GetArticleId()
	s.mu.Lock()
	s.asked = append(s.asked, id)
	s.mu.Unlock()
	if err := s.errs[id]; err != nil {
		return nil, err
	}
	return connect.NewResponse(&datahubv1.GetArticleByIDResponse{Article: s.articles[id]}), nil
}

func TestPublicationDates_KeepsOnlyKnownDates(t *testing.T) {
	published := time.Date(2026, 3, 20, 9, 30, 0, 0, time.UTC)
	saved := timestamppb.New(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	stub := &stubArticleByIDClient{
		articles: map[string]*datahubv1.ArticleWithTags{
			"known":   {Id: "known", CreatedAt: saved, PublishedAt: timestamppb.New(published)},
			"undated": {Id: "undated", CreatedAt: saved},
		},
		errs: map[string]error{
			"gone":   connect.NewError(connect.CodeNotFound, errors.New("article not found")),
			"broken": connect.NewError(connect.CodeInternal, errors.New("failed to get article")),
		},
	}
	client := NewDataHubPublicationDatesClient(stub, testLogger())

	got := client.PublicationDates(context.Background(), []string{"known", "undated", "gone", "broken", "known", ""})

	assert.Equal(t, map[string]time.Time{"known": published}, got,
		"a save time, a missing row and a failed lookup are all unknown dates")
	assert.ElementsMatch(t, []string{"known", "undated", "gone", "broken"}, stub.asked,
		"each article is asked for once and an empty ID never")
}
