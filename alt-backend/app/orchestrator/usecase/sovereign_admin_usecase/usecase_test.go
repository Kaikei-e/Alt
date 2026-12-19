package sovereign_admin_usecase_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/di"
)

type sovereignAdminUsecaseContract interface {
	GetStorageStats(ctx context.Context) ([]byte, error)
	ListSnapshots(ctx context.Context) ([]byte, error)
	GetLatestSnapshot(ctx context.Context) ([]byte, error)
	CreateSnapshot(ctx context.Context) ([]byte, error)
	GetRetentionStatus(ctx context.Context) ([]byte, error)
	GetEligiblePartitions(ctx context.Context) ([]byte, error)
	RunRetention(ctx context.Context, dryRun bool) ([]byte, error)
}

func TestSovereignAdminUsecase_WiredOnApplicationComponents(t *testing.T) {
	containerType := reflect.TypeFor[di.ApplicationComponents]()
	field, ok := containerType.FieldByName("SovereignAdminUsecase")
	require.True(t, ok, "di.ApplicationComponents must expose SovereignAdminUsecase for /v1/dashboard/sovereign/* handlers (ADR-001088)")

	contractType := reflect.TypeFor[sovereignAdminUsecaseContract]()
	assert.True(t, field.Type.Implements(contractType),
		"SovereignAdminUsecase (%s) must implement all 7 sovereign admin operations", field.Type)
}
