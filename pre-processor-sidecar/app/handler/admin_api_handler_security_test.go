package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"pre-processor-sidecar/security"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingAuthenticator struct {
	validateCalled bool
}

func (a *recordingAuthenticator) ValidateKubernetesServiceAccountToken(token string) (*security.ServiceAccountInfo, error) {
	a.validateCalled = true
	return &security.ServiceAccountInfo{
		Subject:   "system:serviceaccount:test:admin",
		Namespace: "test",
		Name:      "admin",
		UID:       "test-uid",
	}, nil
}

func (a *recordingAuthenticator) HasAdminPermissions(info *security.ServiceAccountInfo) bool {
	return true
}

func TestAdminAPIHandler_HandleTokenStatus_RequiresHTTPS(t *testing.T) {
	tests := map[string]struct {
		trustProxyHeaders string
		forwardedProto    string
	}{
		"plaintext_without_tls_rejected": {
			trustProxyHeaders: "",
			forwardedProto:    "",
		},
		"untrusted_forwarded_proto_rejected": {
			trustProxyHeaders: "false",
			forwardedProto:    "https",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TRUST_PROXY_HEADERS", tc.trustProxyHeaders)
			auth := &recordingAuthenticator{}
			h := newTestAdminAPIHandler(auth, &MockRateLimiter{})

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/admin/oauth2/token-status", nil)
			req.Header.Set("Authorization", "Bearer test-token")
			if tc.forwardedProto != "" {
				req.Header.Set("X-Forwarded-Proto", tc.forwardedProto)
			}
			rec := httptest.NewRecorder()

			h.HandleTokenStatus(rec, req)

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.False(t, auth.validateCalled, "authenticator must not run on plaintext requests")

			var resp ErrorResponse
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			assert.Equal(t, "HTTPS_REQUIRED", resp.ErrorCode)
		})
	}
}
