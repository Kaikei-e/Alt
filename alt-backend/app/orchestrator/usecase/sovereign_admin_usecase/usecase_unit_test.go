package sovereign_admin_usecase_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/orchestrator/usecase/sovereign_admin_usecase"
)

type stubSovereignAdminPort struct {
	lastDryRun bool
	payload    []byte
	err        error
}

func (s *stubSovereignAdminPort) GetStorageStats(context.Context) ([]byte, error) {
	return s.payload, s.err
}
func (s *stubSovereignAdminPort) ListSnapshots(context.Context) ([]byte, error) {
	return s.payload, s.err
}
func (s *stubSovereignAdminPort) GetLatestSnapshot(context.Context) ([]byte, error) {
	return s.payload, s.err
}
func (s *stubSovereignAdminPort) CreateSnapshot(context.Context) ([]byte, error) {
	return s.payload, s.err
}
func (s *stubSovereignAdminPort) GetRetentionStatus(context.Context) ([]byte, error) {
	return s.payload, s.err
}
func (s *stubSovereignAdminPort) GetEligiblePartitions(context.Context) ([]byte, error) {
	return s.payload, s.err
}
func (s *stubSovereignAdminPort) RunRetention(_ context.Context, dryRun bool) ([]byte, error) {
	s.lastDryRun = dryRun
	return s.payload, s.err
}

func TestNewSovereignAdminUsecase_NilPortPanics(t *testing.T) {
	assert.Panics(t, func() {
		sovereign_admin_usecase.NewSovereignAdminUsecase(nil)
	})
}

func TestSovereignAdminUsecase_DelegatesAllOperations(t *testing.T) {
	port := &stubSovereignAdminPort{payload: []byte(`{"ok":true}`)}
	uc := sovereign_admin_usecase.NewSovereignAdminUsecase(port)
	ctx := context.Background()

	for _, fn := range []func() ([]byte, error){
		func() ([]byte, error) { return uc.GetStorageStats(ctx) },
		func() ([]byte, error) { return uc.ListSnapshots(ctx) },
		func() ([]byte, error) { return uc.GetLatestSnapshot(ctx) },
		func() ([]byte, error) { return uc.CreateSnapshot(ctx) },
		func() ([]byte, error) { return uc.GetRetentionStatus(ctx) },
		func() ([]byte, error) { return uc.GetEligiblePartitions(ctx) },
		func() ([]byte, error) { return uc.RunRetention(ctx, true) },
	} {
		got, err := fn()
		require.NoError(t, err)
		assert.JSONEq(t, `{"ok":true}`, string(got))
	}
	assert.True(t, port.lastDryRun)
}
