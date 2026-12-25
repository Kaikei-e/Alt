package sovereign_client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"rag-orchestrator/internal/usecase"
)

func TestAppendEventClient_SendsNoAuthorizationHeader(t *testing.T) {
	var receivedAuth string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"eventSeq": 1}`))
	}))
	defer ts.Close()

	client := NewAppendEventClient(ts.URL, ts.Client())
	err := client.EmitAugurConversationLinked(context.Background(), usecase.AugurConversationLinkedInput{
		UserID:         uuid.New(),
		TenantID:       uuid.New(),
		ConversationID: uuid.New(),
		EntryKey:       "entry:test",
		LensModeID:     "default",
		LinkedAt:       time.Now().UnixMilli(),
	})
	require.NoError(t, err)
	assert.Empty(t, receivedAuth)
}
