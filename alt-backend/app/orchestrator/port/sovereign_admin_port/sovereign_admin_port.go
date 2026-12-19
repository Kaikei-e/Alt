package sovereign_admin_port

import "context"

// SovereignAdminPort accesses knowledge-sovereign's admin HTTP surface.
type SovereignAdminPort interface {
	GetStorageStats(ctx context.Context) ([]byte, error)
	ListSnapshots(ctx context.Context) ([]byte, error)
	GetLatestSnapshot(ctx context.Context) ([]byte, error)
	CreateSnapshot(ctx context.Context) ([]byte, error)
	GetRetentionStatus(ctx context.Context) ([]byte, error)
	GetEligiblePartitions(ctx context.Context) ([]byte, error)
	RunRetention(ctx context.Context, dryRun bool) ([]byte, error)
}
