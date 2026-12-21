package config

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig_RemovesAltServiceAndIgnoresAltBackendHost(t *testing.T) {
	t.Run("loads without ALT_BACKEND_HOST and Config no longer defines AltService", func(t *testing.T) {
		t.Setenv("ALT_BACKEND_HOST", "")
		require.NoError(t, os.Unsetenv("ALT_BACKEND_HOST"))

		cfg, err := LoadConfig()
		require.NoError(t, err)
		require.NotNil(t, cfg)

		_, hasAltService := reflect.TypeOf(*cfg).FieldByName("AltService")
		assert.False(t, hasAltService, "dead AltServiceConfig field must be removed from Config")
	})

	t.Run("ignores leftover ALT_BACKEND_HOST in shared .env", func(t *testing.T) {
		t.Setenv("ALT_BACKEND_HOST", "http://alt-backend:9102")

		cfg, err := LoadConfig()
		require.NoError(t, err)
		require.NotNil(t, cfg)

		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "alt_service")
		assert.NotContains(t, string(raw), "http://alt-backend:9102")
	})
}
