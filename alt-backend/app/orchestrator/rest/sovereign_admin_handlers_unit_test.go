package rest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/di"
	"alt/domain"
	"alt/orchestrator/usecase/sovereign_admin_usecase"
	"alt/utils/errors"
	"alt/utils/logger"
)

type stubSovereignAdminPort struct {
	lastDryRun *bool
	err        error
}

func (s *stubSovereignAdminPort) GetStorageStats(context.Context) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`{"tables":[{"name":"knowledge_events","row_count":10,"total_size":"128 kB","total_bytes":131072,"is_partitioned":true}]}`), nil
}

func (s *stubSovereignAdminPort) ListSnapshots(context.Context) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`{"snapshots":[]}`), nil
}

func (s *stubSovereignAdminPort) GetLatestSnapshot(context.Context) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`null`), nil
}

func (s *stubSovereignAdminPort) CreateSnapshot(context.Context) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`{"snapshot_id":"11111111-2222-3333-4444-555555555555","status":"valid"}`), nil
}

func (s *stubSovereignAdminPort) GetRetentionStatus(context.Context) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`{"logs":[]}`), nil
}

func (s *stubSovereignAdminPort) GetEligiblePartitions(context.Context) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`{"partitions":[]}`), nil
}

func (s *stubSovereignAdminPort) RunRetention(_ context.Context, dryRun bool) ([]byte, error) {
	s.lastDryRun = &dryRun
	if s.err != nil {
		return nil, s.err
	}
	return []byte(`{"dry_run":true,"actions":[]}`), nil
}

func TestSovereignAdminRoutes_AdminHappyPathsAndDefaults(t *testing.T) {
	logger.InitLogger()
	port := &stubSovereignAdminPort{}
	container := &di.ApplicationComponents{
		SovereignAdminUsecase: sovereign_admin_usecase.NewSovereignAdminUsecase(port),
	}

	e := echo.New()
	v1 := e.Group("/v1")
	registerDashboardRoutes(v1, container, testAuthCfg())
	adminToken := signRESTTestToken(t, domain.UserRoleAdmin)

	for _, rt := range sovereignAdminRoutesTable {
		t.Run(rt.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, strings.NewReader(rt.body))
			req.Header.Set("X-Alt-Backend-Token", adminToken)
			if rt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		})
	}

	t.Run("POST retention/run defaults dry_run to true when body is empty", func(t *testing.T) {
		port.lastDryRun = nil
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/dashboard/sovereign/retention/run", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, port.lastDryRun)
		assert.True(t, *port.lastDryRun)
	})

	t.Run("POST retention/run honors explicit dry_run false", func(t *testing.T) {
		port.lastDryRun = nil
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/dashboard/sovereign/retention/run", strings.NewReader(`{"dry_run":false}`))
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.NotNil(t, port.lastDryRun)
		assert.False(t, *port.lastDryRun)
	})

	t.Run("upstream gateway error maps to 502 Bad Gateway", func(t *testing.T) {
		errPort := &stubSovereignAdminPort{
			err: errors.NewExternalAPIContextError("upstream failed", "gateway", "SovereignAdminGateway", "GetStorageStats", nil, nil),
		}
		errContainer := &di.ApplicationComponents{
			SovereignAdminUsecase: sovereign_admin_usecase.NewSovereignAdminUsecase(errPort),
		}
		eErr := echo.New()
		registerDashboardRoutes(eErr.Group("/v1"), errContainer, testAuthCfg())

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/sovereign/storage/stats", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		eErr.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusBadGateway, rec.Code)
	})
}
