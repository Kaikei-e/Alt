package morning_letter_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"alt/domain"
	morningletterv2 "alt/gen/proto/alt/morning_letter/v2"
	"alt/gen/proto/alt/morning_letter/v2/morningletterv2connect"
	"alt/mocks"
	"alt/orchestrator/connect/v2/morning_letter"
	"alt/orchestrator/gateway/morning_letter_connect_gateway"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type recordingRag struct {
	morningletterv2connect.UnimplementedMorningLetterServiceHandler
	received *morningletterv2.StreamChatRequest
}

func (r *recordingRag) StreamChat(
	_ context.Context,
	req *connect.Request[morningletterv2.StreamChatRequest],
	stream *connect.ServerStream[morningletterv2.StreamChatResponse],
) error {
	r.received = req.Msg
	return stream.Send(&morningletterv2.StreamChatResponse{Kind: "done"})
}

func serveHTTP2(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func TestStreamChat_PassesTheOpenEditionToRagOrchestrator(t *testing.T) {
	edition := "2026-04-07"
	tests := map[string]*string{
		"open edition":            &edition,
		"no edition means latest": nil,
	}
	for name, targetDate := range tests {
		t.Run(name, func(t *testing.T) {
			rag := &recordingRag{}
			ragMux := http.NewServeMux()
			ragMux.Handle(morningletterv2connect.NewMorningLetterServiceHandler(rag))
			ragServer := serveHTTP2(t, ragMux)

			gateway := morning_letter_connect_gateway.NewGateway(ragServer.Client(), ragServer.URL, slog.Default())
			handler := morning_letter.NewHandler(gateway, mocks.NewMockMorningLetterUsecase(gomock.NewController(t)), slog.Default())
			_, chat := morningletterv2connect.NewMorningLetterServiceHandler(handler)
			backend := serveHTTP2(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				chat.ServeHTTP(w, r.WithContext(domain.SetUserContext(r.Context(), &domain.UserContext{
					UserID:    uuid.New(),
					Email:     "test@example.com",
					Role:      domain.UserRoleUser,
					ExpiresAt: time.Now().Add(time.Hour),
				})))
			}))

			stream, err := morningletterv2connect.NewMorningLetterServiceClient(backend.Client(), backend.URL).StreamChat(
				t.Context(),
				connect.NewRequest(&morningletterv2.StreamChatRequest{
					Messages:    []*morningletterv2.ChatMessage{{Role: "user", Content: "What happened?"}},
					WithinHours: 48,
					TargetDate:  targetDate,
				}),
			)
			require.NoError(t, err)
			require.True(t, stream.Receive(), "stream error: %v", stream.Err())
			require.False(t, stream.Receive())
			require.NoError(t, stream.Err())
			require.NoError(t, stream.Close())

			require.NotNil(t, rag.received)
			assert.Equal(t, int32(48), rag.received.GetWithinHours())
			assert.Equal(t, targetDate, rag.received.TargetDate)
		})
	}
}
