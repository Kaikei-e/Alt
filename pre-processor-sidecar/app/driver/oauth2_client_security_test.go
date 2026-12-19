package driver

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOAuth2Client_RefreshToken_ErrorBodyRedactedAndTruncated(t *testing.T) {
	const (
		secretMarker   = "super-secret-oauth-token-value-98765"
		maxLoggedBytes = 256
	)
	padding := strings.Repeat("x", 600)

	tests := map[string]struct {
		statusCode int
		body       string
	}{
		"unauthorized_with_secret_and_long_body": {
			statusCode: http.StatusUnauthorized,
			body:       `{"error":"invalid_client","error_description":"rejected access_token=` + secretMarker + ` ` + padding + `"}`,
		},
		"bad_request_with_secret_and_long_body": {
			statusCode: http.StatusBadRequest,
			body:       `{"error":"invalid_request","error_description":"echoed refresh_token=` + secretMarker + ` ` + padding + `"}`,
		},
		"unexpected_status_with_secret_and_long_body": {
			statusCode: http.StatusTeapot,
			body:       `upstream error token=` + secretMarker + ` ` + padding,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, err := w.Write([]byte(tc.body))
				assert.NoError(t, err)
			}))
			defer srv.Close()

			var logBuf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

			client := NewOAuth2Client("test-client-id", "test-client-secret", srv.URL, logger)
			client.primaryBaseURL = srv.URL

			_, err := client.RefreshToken(context.Background(), "refresh-token-under-test")
			require.Error(t, err)
			assert.NotContains(t, err.Error(), secretMarker, "returned error must not leak secret material from OAuth error body")

			logOutput := logBuf.String()
			assert.NotContains(t, logOutput, secretMarker, "logs must not contain raw secret material from OAuth error body")

			lines := strings.Split(strings.TrimSpace(logOutput), "\n")
			foundStatus := false
			for _, line := range lines {
				var entry map[string]any
				require.NoError(t, json.Unmarshal([]byte(line), &entry))
				if sc, ok := entry["status_code"]; ok {
					scFloat, isFloat := sc.(float64)
					require.True(t, isFloat, "expected numeric status_code")
					assert.Equal(t, tc.statusCode, int(scFloat))
					foundStatus = true
				}
				if bodyVal, ok := entry["response_body"].(string); ok {
					assert.LessOrEqual(t, len(bodyVal), maxLoggedBytes, "logged response_body must be truncated")
				}
			}
			assert.True(t, foundStatus, "expected status_code field in error log")
		})
	}
}
