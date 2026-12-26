//go:build contract

package contract

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProviderStub_FetchTagCloudRejectsCallersWithoutUserID(t *testing.T) {
	url := fmt.Sprintf("http://127.0.0.1:%d/services.datahub.v1.DataHubService/FetchTagCloud", startStubServer(t))

	resp, err := http.Post(url, "application/json", strings.NewReader(`{"limit":300}`))
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)

	var body struct {
		Code string `json:"code"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	require.Equal(t, "invalid_argument", body.Code)
}
