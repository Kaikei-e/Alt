package mqhub

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"mq-hub/domain"
	mqhubv1 "mq-hub/gen/proto/services/mqhub/v1"
	"mq-hub/usecase"
)

func TestC03_StreamValidation_ZeroRedisWrites(t *testing.T) {
	mockPort := new(MockStreamPort)
	uc := usecase.NewPublishUsecase(mockPort)
	handler := NewHandler(uc)
	ctx := context.Background()

	t.Run("Publish with invalid stream returns InvalidArgument with zero writes", func(t *testing.T) {
		req := connect.NewRequest(&mqhubv1.PublishRequest{
			Stream: "malicious:stream:bypass",
			Event: &mqhubv1.Event{
				EventId:   "evt-1",
				EventType: "ArticleCreated",
				Source:    "alt-backend",
			},
		})
		_, err := handler.Publish(ctx, req)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "invalid stream key")
		mockPort.AssertNotCalled(t, "Publish")
	})

	t.Run("PublishBatch with invalid stream returns InvalidArgument with zero writes", func(t *testing.T) {
		req := connect.NewRequest(&mqhubv1.PublishBatchRequest{
			Stream: "invalid:stream",
			Events: []*mqhubv1.Event{
				{
					EventId:   "evt-1",
					EventType: "ArticleCreated",
					Source:    "alt-backend",
				},
			},
		})
		_, err := handler.PublishBatch(ctx, req)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "invalid stream key")
		mockPort.AssertNotCalled(t, "PublishBatch")
	})

	t.Run("CreateConsumerGroup with invalid stream returns InvalidArgument and prevents MKSTREAM bypass", func(t *testing.T) {
		req := connect.NewRequest(&mqhubv1.CreateConsumerGroupRequest{
			Stream:  "unauthorized:stream:attempt",
			Group:   string(domain.ConsumerGroupPreProcessor),
			StartId: "0",
		})
		_, err := handler.CreateConsumerGroup(ctx, req)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "invalid stream key")
		mockPort.AssertNotCalled(t, "CreateConsumerGroup")
	})

	t.Run("CreateConsumerGroup with invalid consumer group returns InvalidArgument", func(t *testing.T) {
		req := connect.NewRequest(&mqhubv1.CreateConsumerGroupRequest{
			Stream:  string(domain.StreamKeyArticles),
			Group:   "attacker-group",
			StartId: "0",
		})
		_, err := handler.CreateConsumerGroup(ctx, req)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "invalid consumer group")
		mockPort.AssertNotCalled(t, "CreateConsumerGroup")
	})

	t.Run("GetStreamInfo with invalid stream returns InvalidArgument with zero writes", func(t *testing.T) {
		req := connect.NewRequest(&mqhubv1.GetStreamInfoRequest{
			Stream: "malicious:stream:bypass",
		})
		_, err := handler.GetStreamInfo(ctx, req)
		require.Error(t, err)
		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Contains(t, err.Error(), "invalid stream key")
		mockPort.AssertNotCalled(t, "GetStreamInfo")
	})

	t.Run("All 5 canonical public streams including DLQ are accepted", func(t *testing.T) {
		canonicalStreams := []domain.StreamKey{
			domain.StreamKeyArticles,
			domain.StreamKeySummaries,
			domain.StreamKeyTags,
			domain.StreamKeyIndex,
			domain.StreamKeyArticlesDLQ,
		}

		for _, s := range canonicalStreams {
			mockPort.On("Publish", ctx, s, mock.AnythingOfType("*domain.Event")).
				Return("123-0", nil).Once()

			req := connect.NewRequest(&mqhubv1.PublishRequest{
				Stream: string(s),
				Event: &mqhubv1.Event{
					EventId:   "test-canonical",
					EventType: "ArticleCreated",
					Source:    "alt-backend",
				},
			})

			resp, err := handler.Publish(ctx, req)
			require.NoError(t, err, "Stream %s should be valid", s)
			assert.True(t, resp.Msg.GetSuccess())
		}
		mockPort.AssertExpectations(t)
	})
}
