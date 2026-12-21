package dashboard_usecase

import (
	"context"

	"alt/orchestrator/port/dashboard_port"
)

// DashboardMetricsUsecase provides dashboard metrics operations.
type DashboardMetricsUsecase struct {
	port dashboard_port.DashboardMetricsPort
}

// NewDashboardMetricsUsecase creates a new DashboardMetricsUsecase.
func NewDashboardMetricsUsecase(port dashboard_port.DashboardMetricsPort) *DashboardMetricsUsecase {
	return &DashboardMetricsUsecase{port: port}
}

// GetMetrics fetches system metrics.
func (u *DashboardMetricsUsecase) GetMetrics(ctx context.Context, metricType string, windowSeconds, limit int64) ([]byte, error) {
	return u.port.GetMetrics(ctx, metricType, windowSeconds, limit)
}

// GetOverview fetches recent activity overview.
func (u *DashboardMetricsUsecase) GetOverview(ctx context.Context, windowSeconds, limit int64) ([]byte, error) {
	return u.port.GetOverview(ctx, windowSeconds, limit)
}

// GetLogs fetches error logs.
func (u *DashboardMetricsUsecase) GetLogs(ctx context.Context, windowSeconds, limit int64) ([]byte, error) {
	return u.port.GetLogs(ctx, windowSeconds, limit)
}

// GetJobs fetches admin jobs.
func (u *DashboardMetricsUsecase) GetJobs(ctx context.Context, windowSeconds, limit int64) ([]byte, error) {
	return u.port.GetJobs(ctx, windowSeconds, limit)
}

// GetJobProgress fetches recap job progress for the authenticated user.
func (u *DashboardMetricsUsecase) GetJobProgress(ctx context.Context, userID string, windowSeconds, limit int64) ([]byte, error) {
	return u.port.GetJobProgress(ctx, userID, windowSeconds, limit)
}

// GetJobStats fetches recap job statistics.
func (u *DashboardMetricsUsecase) GetJobStats(ctx context.Context) ([]byte, error) {
	return u.port.GetJobStats(ctx)
}

// TriggerThreeDaysRecap triggers a 3-day recap generation job.
func (u *DashboardMetricsUsecase) TriggerThreeDaysRecap(ctx context.Context, payload []byte) ([]byte, int, error) {
	return u.port.TriggerThreeDaysRecap(ctx, payload)
}

// TriggerTopicCards triggers a topic-cards generation job.
func (u *DashboardMetricsUsecase) TriggerTopicCards(ctx context.Context, payload []byte) ([]byte, int, error) {
	return u.port.TriggerTopicCards(ctx, payload)
}
