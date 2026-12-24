package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRequirePeerProcedure_DefaultPolicy(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := RequirePeerProcedure(nil, okHandler)

	cases := []struct {
		name       string
		cn         string
		path       string
		wantStatus int
	}{
		{
			name:       "alt-backend allowed GenerateTagsForArticle",
			cn:         "alt-backend",
			path:       "/services.mqhub.v1.MQHubService/GenerateTagsForArticle",
			wantStatus: http.StatusOK,
		},
		{
			name:       "alt-backend allowed HealthCheck",
			cn:         "alt-backend",
			path:       "/services.mqhub.v1.MQHubService/HealthCheck",
			wantStatus: http.StatusOK,
		},
		{
			name:       "alt-backend denied Publish",
			cn:         "alt-backend",
			path:       "/services.mqhub.v1.MQHubService/Publish",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "alt-backend denied PublishBatch",
			cn:         "alt-backend",
			path:       "/services.mqhub.v1.MQHubService/PublishBatch",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "alt-data-hub allowed Publish",
			cn:         "alt-data-hub",
			path:       "/services.mqhub.v1.MQHubService/Publish",
			wantStatus: http.StatusOK,
		},
		{
			name:       "alt-data-hub allowed PublishBatch",
			cn:         "alt-data-hub",
			path:       "/services.mqhub.v1.MQHubService/PublishBatch",
			wantStatus: http.StatusOK,
		},
		{
			name:       "alt-data-hub allowed HealthCheck",
			cn:         "alt-data-hub",
			path:       "/services.mqhub.v1.MQHubService/HealthCheck",
			wantStatus: http.StatusOK,
		},
		{
			name:       "alt-data-hub denied GenerateTagsForArticle",
			cn:         "alt-data-hub",
			path:       "/services.mqhub.v1.MQHubService/GenerateTagsForArticle",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "alt-data-hub denied CreateConsumerGroup",
			cn:         "alt-data-hub",
			path:       "/services.mqhub.v1.MQHubService/CreateConsumerGroup",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "alt-data-hub denied GetStreamInfo",
			cn:         "alt-data-hub",
			path:       "/services.mqhub.v1.MQHubService/GetStreamInfo",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "unknown peer denied HealthCheck",
			cn:         "recap-worker",
			path:       "/services.mqhub.v1.MQHubService/HealthCheck",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "unknown path denied",
			cn:         "alt-backend",
			path:       "/health",
			wantStatus: http.StatusForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, reqWithVerifiedCN(t, tc.path, tc.cn))
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}
