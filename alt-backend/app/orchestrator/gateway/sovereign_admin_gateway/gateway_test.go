package sovereign_admin_gateway_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/config"
)

func TestSovereignAdminGateway_ConfigAndCleanArchitectureLayersExist(t *testing.T) {
	t.Run("config.SovereignConfig exposes admin auth fields for knowledge-sovereign :9501", func(t *testing.T) {
		cfgType := reflect.TypeFor[config.SovereignConfig]()

		_, hasMetricsURL := cfgType.FieldByName("MetricsURL")
		assert.True(t, hasMetricsURL, "SovereignConfig.MetricsURL must target knowledge-sovereign :9501")

		for _, fieldName := range []string{"AdminToken", "AdminTokenFile", "AdminAuth"} {
			_, ok := cfgType.FieldByName(fieldName)
			assert.True(t, ok, "SovereignConfig.%s is required for sovereign admin Bearer auth (ADR-001088)", fieldName)
		}
	})

	t.Run("Clean Architecture Port, Gateway and Driver packages exist for sovereign admin", func(t *testing.T) {
		for _, relDir := range []string{
			filepath.Join("..", "..", "port", "sovereign_admin_port"),
			filepath.Join("..", "..", "driver", "sovereign_admin_driver"),
			filepath.Join("."),
		} {
			entries, err := os.ReadDir(relDir)
			require.NoError(t, err, "layer directory %s must exist (ADR-001088)", relDir)

			hasProdGo := false
			for _, entry := range entries {
				name := entry.Name()
				if filepath.Ext(name) == ".go" && len(name) > len("_test.go") && name[len(name)-len("_test.go"):] != "_test.go" {
					hasProdGo = true
					break
				}
			}
			assert.True(t, hasProdGo, "layer directory %s must contain production Go implementation (Handler -> Usecase -> Port -> Gateway -> Driver)", relDir)
		}
	})
}
