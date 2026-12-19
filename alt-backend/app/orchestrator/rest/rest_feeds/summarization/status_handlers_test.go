package summarization

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"alt/config"
	"alt/di"
	"alt/orchestrator/driver/preprocessor_client"
	"alt/orchestrator/gateway/preprocessor_summarize_gateway"
	"alt/utils/logger"

	"github.com/google/uuid"
	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRestHandleSummarizeFeedStatus_InvalidJobIDReturnsBadRequest(t *testing.T) {
	logger.InitLogger()

	tests := []struct {
		name  string
		jobID string
	}{
		{name: "non-uuid", jobID: "job-123"},
		{name: "nil uuid", jobID: uuid.Nil.String()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer server.Close()

			client := preprocessor_client.NewClientWithTransport(server.URL, server.Client().Transport)
			container := &di.ApplicationComponents{
				PreProcessorSummarizeGateway: preprocessor_summarize_gateway.NewGateway(client),
			}
			handler := RestHandleSummarizeFeedStatus(container, &config.Config{})

			e := echo.New()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/feeds/summarize/status/"+tc.jobID, nil)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)
			c.SetPathValues(echo.PathValues{{Name: "job_id", Value: tc.jobID}})

			err := handler(c)
			require.Error(t, err)
			var httpErr *echo.HTTPError
			require.ErrorAs(t, err, &httpErr)
			assert.Equal(t, http.StatusBadRequest, httpErr.Code)
			assert.False(t, called, "upstream pre-processor must not be called for invalid job_id %q", tc.jobID)
		})
	}
}
