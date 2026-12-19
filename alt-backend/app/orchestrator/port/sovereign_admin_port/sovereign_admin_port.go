package sovereign_admin_port

import "context"

// SovereignAdminPort abstracts knowledge-sovereign's :9501 admin HTTP surface
// for the dashboard usecase layer.
type SovereignAdminPort interface {
	GetStorageStats(ctx context.Context) ([]byte, error)
	ListSnapshots(ctx context.Context) ([]byte, error)
	GetLatestSnapshot(ctx context.Context) ([]byte, error)
	CreateSnapshot(ctx context.Context) ([]byte, error)
	GetRetentionStatus(ctx context.Context) ([]byte, error)
	GetEligiblePartitions(ctx context.Context) ([]byte, error)
	RunRetention(ctx context.Context, dryRun bool) ([]byte, error)
}
