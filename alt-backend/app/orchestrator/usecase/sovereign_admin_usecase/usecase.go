package sovereign_admin_usecase

import (
	"context"

	"alt/orchestrator/port/sovereign_admin_port"
)

// SovereignAdminUsecase orchestrates the 7 knowledge-sovereign admin dashboard
// operations exposed under /v1/dashboard/sovereign/*.
type SovereignAdminUsecase struct {
	port sovereign_admin_port.SovereignAdminPort
}

// NewSovereignAdminUsecase constructs a SovereignAdminUsecase. Passing a nil
// port panics rather than falling back silently (di-wiring rule).
func NewSovereignAdminUsecase(port sovereign_admin_port.SovereignAdminPort) *SovereignAdminUsecase {
	if port == nil {
		panic("sovereign_admin_usecase.NewSovereignAdminUsecase: port must not be nil")
	}
	return &SovereignAdminUsecase{port: port}
}

func (u *SovereignAdminUsecase) requirePort() sovereign_admin_port.SovereignAdminPort {
	if u == nil || u.port == nil {
		panic("sovereign_admin_usecase: port is nil")
	}
	return u.port
}

func (u *SovereignAdminUsecase) GetStorageStats(ctx context.Context) ([]byte, error) {
	return u.requirePort().GetStorageStats(ctx)
}

func (u *SovereignAdminUsecase) ListSnapshots(ctx context.Context) ([]byte, error) {
	return u.requirePort().ListSnapshots(ctx)
}

func (u *SovereignAdminUsecase) GetLatestSnapshot(ctx context.Context) ([]byte, error) {
	return u.requirePort().GetLatestSnapshot(ctx)
}

func (u *SovereignAdminUsecase) CreateSnapshot(ctx context.Context) ([]byte, error) {
	return u.requirePort().CreateSnapshot(ctx)
}

func (u *SovereignAdminUsecase) GetRetentionStatus(ctx context.Context) ([]byte, error) {
	return u.requirePort().GetRetentionStatus(ctx)
}

func (u *SovereignAdminUsecase) GetEligiblePartitions(ctx context.Context) ([]byte, error) {
	return u.requirePort().GetEligiblePartitions(ctx)
}

func (u *SovereignAdminUsecase) RunRetention(ctx context.Context, dryRun bool) ([]byte, error) {
	return u.requirePort().RunRetention(ctx, dryRun)
}
