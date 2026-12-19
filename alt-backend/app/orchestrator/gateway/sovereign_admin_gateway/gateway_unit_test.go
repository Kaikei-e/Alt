package sovereign_admin_gateway_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/orchestrator/driver/sovereign_admin_driver"
	"alt/orchestrator/gateway/sovereign_admin_gateway"
	"alt/utils/errors"
)

func TestNewGateway_NilDriverPanics(t *testing.T) {
	assert.Panics(t, func() {
		sovereign_admin_gateway.NewGateway(nil)
	})
}

func TestGateway_DelegatesAndWrapsUpstreamErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/admin/storage/stats" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tables":[]}`))
			return
		}
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}))
	defer srv.Close()

	gw := sovereign_admin_gateway.NewGateway(sovereign_admin_driver.NewClient(srv.URL, "tok", srv.Client()))

	data, err := gw.GetStorageStats(context.Background())
	require.NoError(t, err)
	assert.JSONEq(t, `{"tables":[]}`, string(data))

	_, err = gw.ListSnapshots(context.Background())
	require.Error(t, err)
	var ctxErr *errors.AppContextError
	require.ErrorAs(t, err, &ctxErr)
	assert.Equal(t, http.StatusBadGateway, ctxErr.HTTPStatusCode())
}
