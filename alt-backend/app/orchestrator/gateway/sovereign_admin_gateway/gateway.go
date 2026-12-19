package sovereign_admin_gateway

import (
	"context"

	"alt/orchestrator/driver/sovereign_admin_driver"
	"alt/orchestrator/port/sovereign_admin_port"
	"alt/utils/errors"
)

var _ sovereign_admin_port.SovereignAdminPort = (*Gateway)(nil)

// Gateway wraps sovereign_admin_driver behind SovereignAdminPort and translates
// upstream transport failures into sanitized external-API errors.
type Gateway struct {
	driver *sovereign_admin_driver.Client
}

// NewGateway constructs a Gateway. Passing a nil driver panics rather than
// falling back silently (di-wiring rule).
func NewGateway(driver *sovereign_admin_driver.Client) *Gateway {
	if driver == nil {
		panic("sovereign_admin_gateway.NewGateway: driver must not be nil")
	}
	return &Gateway{driver: driver}
}

func (g *Gateway) requireDriver() *sovereign_admin_driver.Client {
	if g == nil || g.driver == nil {
		panic("sovereign_admin_gateway: driver is nil")
	}
	return g.driver
}

func wrapUpstreamErr(operation string, err error) error {
	return errors.NewExternalAPIContextError(
		"knowledge-sovereign admin request failed",
		"gateway",
		"SovereignAdminGateway",
		operation,
		err,
		nil,
	)
}

func (g *Gateway) GetStorageStats(ctx context.Context) ([]byte, error) {
	data, err := g.requireDriver().GetStorageStats(ctx)
	if err != nil {
		return nil, wrapUpstreamErr("GetStorageStats", err)
	}
	return data, nil
}

func (g *Gateway) ListSnapshots(ctx context.Context) ([]byte, error) {
	data, err := g.requireDriver().ListSnapshots(ctx)
	if err != nil {
		return nil, wrapUpstreamErr("ListSnapshots", err)
	}
	return data, nil
}

func (g *Gateway) GetLatestSnapshot(ctx context.Context) ([]byte, error) {
	data, err := g.requireDriver().GetLatestSnapshot(ctx)
	if err != nil {
		return nil, wrapUpstreamErr("GetLatestSnapshot", err)
	}
	return data, nil
}

func (g *Gateway) CreateSnapshot(ctx context.Context) ([]byte, error) {
	data, err := g.requireDriver().CreateSnapshot(ctx)
	if err != nil {
		return nil, wrapUpstreamErr("CreateSnapshot", err)
	}
	return data, nil
}

func (g *Gateway) GetRetentionStatus(ctx context.Context) ([]byte, error) {
	data, err := g.requireDriver().GetRetentionStatus(ctx)
	if err != nil {
		return nil, wrapUpstreamErr("GetRetentionStatus", err)
	}
	return data, nil
}

func (g *Gateway) GetEligiblePartitions(ctx context.Context) ([]byte, error) {
	data, err := g.requireDriver().GetEligiblePartitions(ctx)
	if err != nil {
		return nil, wrapUpstreamErr("GetEligiblePartitions", err)
	}
	return data, nil
}

func (g *Gateway) RunRetention(ctx context.Context, dryRun bool) ([]byte, error) {
	data, err := g.requireDriver().RunRetention(ctx, dryRun)
	if err != nil {
		return nil, wrapUpstreamErr("RunRetention", err)
	}
	return data, nil
}
