package rest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v5"
	echomiddleware "github.com/labstack/echo/v5/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"alt/di"
	"alt/domain"
	middleware_custom "alt/middleware"
	dashboard_usecase "alt/orchestrator/usecase/dashboard"
	"alt/utils/logger"
)

type stubDashboardMetricsPort struct {
	metricsPayload     []byte
	overviewPayload    []byte
	logsPayload        []byte
	jobsPayload        []byte
	jobProgressPayload []byte
	jobStatsPayload    []byte
	triggerPayload     []byte
	triggerStatus      int
	capturedUserID     string
	capturedWindow     int64
	capturedLimit      int64
	capturedBody       []byte
	err                error
}

func (s *stubDashboardMetricsPort) GetMetrics(_ context.Context, _ string, _, _ int64) ([]byte, error) {
	return s.metricsPayload, s.err
}

func (s *stubDashboardMetricsPort) GetOverview(_ context.Context, _, _ int64) ([]byte, error) {
	return s.overviewPayload, s.err
}

func (s *stubDashboardMetricsPort) GetLogs(_ context.Context, _, _ int64) ([]byte, error) {
	return s.logsPayload, s.err
}

func (s *stubDashboardMetricsPort) GetJobs(_ context.Context, _, _ int64) ([]byte, error) {
	return s.jobsPayload, s.err
}

func (s *stubDashboardMetricsPort) GetJobProgress(_ context.Context, userID string, windowSeconds, limit int64) ([]byte, error) {
	s.capturedUserID = userID
	s.capturedWindow = windowSeconds
	s.capturedLimit = limit
	return s.jobProgressPayload, s.err
}

func (s *stubDashboardMetricsPort) GetJobStats(_ context.Context) ([]byte, error) {
	return s.jobStatsPayload, s.err
}

func (s *stubDashboardMetricsPort) TriggerThreeDaysRecap(_ context.Context, payload []byte) ([]byte, int, error) {
	s.capturedBody = payload
	return s.triggerPayload, s.triggerStatus, s.err
}

func (s *stubDashboardMetricsPort) TriggerTopicCards(_ context.Context, payload []byte) ([]byte, int, error) {
	s.capturedBody = payload
	return s.triggerPayload, s.triggerStatus, s.err
}

type stubGetRecapJobsUsecase struct {
	jobs []domain.RecapJob
	err  error
}

func (s *stubGetRecapJobsUsecase) Execute(_ context.Context, _, _ int64) ([]domain.RecapJob, error) {
	return s.jobs, s.err
}

var dashboardRoutesTable = []struct {
	name   string
	target string
}{
	{name: "GET /v1/dashboard/metrics", target: "/v1/dashboard/metrics?type=cpu&window=3600&limit=100"},
	{name: "GET /v1/dashboard/overview", target: "/v1/dashboard/overview?window=3600&limit=50"},
	{name: "GET /v1/dashboard/logs", target: "/v1/dashboard/logs?window=3600&limit=50"},
	{name: "GET /v1/dashboard/jobs", target: "/v1/dashboard/jobs?window=3600&limit=50"},
	{name: "GET /v1/dashboard/recap_jobs", target: "/v1/dashboard/recap_jobs?window=3600&limit=50"},
}

func TestDashboardRoutes_Unauthenticated_Returns401(t *testing.T) {
	logger.InitLogger()

	for _, rt := range dashboardRoutesTable {
		t.Run(rt.name, func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, rt.target, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}
}

func TestDashboardRoutes_NonAdminUserContext_Returns403(t *testing.T) {
	logger.InitLogger()
	userToken := signRESTTestToken(t, domain.UserRoleUser)

	for _, rt := range dashboardRoutesTable {
		t.Run(rt.name+" via JWT", func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, rt.target, nil)
			req.Header.Set("X-Alt-Backend-Token", userToken)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusForbidden, rec.Code)
		})

		t.Run(rt.name+" via domain.UserContext", func(t *testing.T) {
			e := echo.New()
			authMW := middleware_custom.NewAuthMiddleware(logger.Logger, testAuthCfg())
			dashboard := e.Group("/v1/dashboard", injectUserContextMiddleware(domain.UserRoleUser), authMW.RequireAdmin())
			dashboard.GET("/metrics", handleGetMetrics(nil))
			dashboard.GET("/overview", handleGetOverview(nil))
			dashboard.GET("/logs", handleGetLogs(nil))
			dashboard.GET("/jobs", handleGetJobs(nil))
			dashboard.GET("/recap_jobs", handleGetRecapJobs(nil))

			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, rt.target, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusForbidden, rec.Code)
		})
	}
}

func TestDashboardRoutes_AdminRole_SucceedsAcrossAll5Routes(t *testing.T) {
	logger.InitLogger()
	stage := "completed"
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)

	metricsPort := &stubDashboardMetricsPort{
		metricsPayload:  []byte(`{"series":[{"name":"cpu"}]}`),
		overviewPayload: []byte(`{"active_jobs":3}`),
		logsPayload:     []byte(`{"logs":[{"level":"ERROR"}]}`),
		jobsPayload:     []byte(`{"jobs":[{"id":"j1"}]}`),
	}
	recapJobsUC := &stubGetRecapJobsUsecase{
		jobs: []domain.RecapJob{
			{
				JobID:     "recap-job-1",
				Status:    "succeeded",
				LastStage: &stage,
				KickedAt:  now,
				UpdatedAt: now,
			},
		},
	}
	container := &di.ApplicationComponents{
		DashboardMetricsUsecase: dashboard_usecase.NewDashboardMetricsUsecase(metricsPort),
		GetRecapJobsUsecase:     recapJobsUC,
	}

	e := echo.New()
	v1 := e.Group("/v1")
	registerDashboardRoutes(v1, container, testAuthCfg())
	adminToken := signRESTTestToken(t, domain.UserRoleAdmin)

	t.Run("GET /v1/dashboard/metrics", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/metrics?type=cpu&window=3600&limit=100", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"series":[{"name":"cpu"}]}`, rec.Body.String())
	})

	t.Run("GET /v1/dashboard/overview", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/overview?window=3600&limit=50", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"active_jobs":3}`, rec.Body.String())
	})

	t.Run("GET /v1/dashboard/logs", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/logs?window=3600&limit=50", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"logs":[{"level":"ERROR"}]}`, rec.Body.String())
	})

	t.Run("GET /v1/dashboard/jobs", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/jobs?window=3600&limit=50", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"jobs":[{"id":"j1"}]}`, rec.Body.String())
	})

	t.Run("GET /v1/dashboard/recap_jobs", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/recap_jobs?window=3600&limit=50", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		var got []domain.RecapJob
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
		require.Len(t, got, 1)
		assert.Equal(t, "recap-job-1", got[0].JobID)
		assert.Equal(t, "succeeded", got[0].Status)
	})
}

var dashboardRecapProxyRoutesTable = []struct {
	name   string
	method string
	target string
}{
	{name: "GET /v1/dashboard/job-progress", method: http.MethodGet, target: "/v1/dashboard/job-progress?user_id=99999999-8888-7777-6666-555555555555&window=3600&limit=10"},
	{name: "GET /v1/dashboard/job-stats", method: http.MethodGet, target: "/v1/dashboard/job-stats"},
	{name: "POST /v1/dashboard/generate/recaps/3days", method: http.MethodPost, target: "/v1/dashboard/generate/recaps/3days"},
	{name: "POST /v1/dashboard/generate/topic-cards", method: http.MethodPost, target: "/v1/dashboard/generate/topic-cards"},
}

func TestDashboardRecapProxyRoutes_Unauthenticated_Returns401(t *testing.T) {
	logger.InitLogger()

	for _, rt := range dashboardRecapProxyRoutesTable {
		t.Run(rt.name, func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, nil)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}
}

func TestDashboardRecapProxyRoutes_NonAdmin_Returns403(t *testing.T) {
	logger.InitLogger()
	userToken := signRESTTestToken(t, domain.UserRoleUser)

	for _, rt := range dashboardRecapProxyRoutesTable {
		t.Run(rt.name, func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, nil)
			req.Header.Set("X-Alt-Backend-Token", userToken)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusForbidden, rec.Code)
		})
	}
}

func TestDashboardRecapProxyRoutes_AdminRegistered(t *testing.T) {
	logger.InitLogger()
	adminToken := signRESTTestToken(t, domain.UserRoleAdmin)

	for _, rt := range dashboardRecapProxyRoutesTable {
		t.Run(rt.name, func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			// Caller-supplied user_id on job-progress must never be honored; handler
			// derives user_id from the authenticated admin JWT subject. Full
			// captured-user_id assertion requires the new port/usecase stub added in GREEN.
			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, nil)
			req.Header.Set("X-Alt-Backend-Token", adminToken)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.NotEqual(t, http.StatusNotFound, rec.Code)
			assert.NotEqual(t, http.StatusMethodNotAllowed, rec.Code)
		})
	}
}

func TestDashboardRecapProxyRoutes_AdminJobProgressUsesAuthenticatedUserID(t *testing.T) {
	logger.InitLogger()
	adminToken := signRESTTestToken(t, domain.UserRoleAdmin)
	port := &stubDashboardMetricsPort{
		jobProgressPayload: []byte(`{"recent_jobs":[]}`),
		jobStatsPayload:    []byte(`{"total_jobs_24h":3}`),
		triggerPayload:     []byte(`{"job_id":"33333333-4444-5555-6666-777777777777","genres":[],"status":"accepted"}`),
		triggerStatus:      http.StatusAccepted,
	}
	container := &di.ApplicationComponents{
		DashboardMetricsUsecase: dashboard_usecase.NewDashboardMetricsUsecase(port),
	}

	e := echo.New()
	v1 := e.Group("/v1")
	registerDashboardRoutes(v1, container, testAuthCfg())

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodGet,
		"/v1/dashboard/job-progress?user_id=99999999-8888-7777-6666-555555555555&window=3600&limit=10",
		nil,
	)
	req.Header.Set("X-Alt-Backend-Token", adminToken)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "11111111-2222-3333-4444-555555555555", port.capturedUserID)
	assert.Equal(t, int64(3600), port.capturedWindow)
	assert.Equal(t, int64(10), port.capturedLimit)
	assert.JSONEq(t, `{"recent_jobs":[]}`, rec.Body.String())

	t.Run("GET /v1/dashboard/job-stats", func(t *testing.T) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/dashboard/job-stats", nil)
		r.Header.Set("X-Alt-Backend-Token", adminToken)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)

		require.Equal(t, http.StatusOK, w.Code)
		assert.JSONEq(t, `{"total_jobs_24h":3}`, w.Body.String())
	})

	t.Run("POST /v1/dashboard/generate/recaps/3days preserves 202", func(t *testing.T) {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/dashboard/generate/recaps/3days", nil)
		r.Header.Set("X-Alt-Backend-Token", adminToken)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)

		require.Equal(t, http.StatusAccepted, w.Code)
		assert.JSONEq(t, `{}`, string(port.capturedBody))
	})

	t.Run("POST /v1/dashboard/generate/topic-cards preserves 409", func(t *testing.T) {
		port.triggerStatus = http.StatusConflict
		port.triggerPayload = []byte(`{"error":"cards job is already running"}`)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/dashboard/generate/topic-cards", nil)
		r.Header.Set("X-Alt-Backend-Token", adminToken)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)

		require.Equal(t, http.StatusConflict, w.Code)
		assert.JSONEq(t, `{"error":"cards job is already running"}`, w.Body.String())
	})
}
