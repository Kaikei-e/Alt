package rest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v5"
	echomiddleware "github.com/labstack/echo/v5/middleware"
	"github.com/stretchr/testify/assert"

	"alt/di"
	"alt/domain"
	middleware_custom "alt/middleware"
	"alt/utils/logger"
)

var sovereignAdminRoutesTable = []struct {
	name   string
	method string
	target string
	body   string
}{
	{name: "GET /v1/dashboard/sovereign/storage/stats", method: http.MethodGet, target: "/v1/dashboard/sovereign/storage/stats"},
	{name: "GET /v1/dashboard/sovereign/snapshots/list", method: http.MethodGet, target: "/v1/dashboard/sovereign/snapshots/list"},
	{name: "GET /v1/dashboard/sovereign/snapshots/latest", method: http.MethodGet, target: "/v1/dashboard/sovereign/snapshots/latest"},
	{name: "POST /v1/dashboard/sovereign/snapshots/create", method: http.MethodPost, target: "/v1/dashboard/sovereign/snapshots/create"},
	{name: "GET /v1/dashboard/sovereign/retention/status", method: http.MethodGet, target: "/v1/dashboard/sovereign/retention/status"},
	{name: "GET /v1/dashboard/sovereign/retention/eligible", method: http.MethodGet, target: "/v1/dashboard/sovereign/retention/eligible"},
	{name: "POST /v1/dashboard/sovereign/retention/run", method: http.MethodPost, target: "/v1/dashboard/sovereign/retention/run", body: `{"dry_run":true}`},
}

func TestSovereignAdminRoutes_Unauthenticated_Returns401(t *testing.T) {
	logger.InitLogger()

	for _, rt := range sovereignAdminRoutesTable {
		t.Run(rt.name, func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, strings.NewReader(rt.body))
			if rt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}
}

func TestSovereignAdminRoutes_NonAdmin_Returns403(t *testing.T) {
	logger.InitLogger()
	userToken := signRESTTestToken(t, domain.UserRoleUser)

	for _, rt := range sovereignAdminRoutesTable {
		t.Run(rt.name+" via JWT", func(t *testing.T) {
			e := echo.New()
			e.Use(echomiddleware.Recover())
			v1 := e.Group("/v1")
			registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, strings.NewReader(rt.body))
			req.Header.Set("X-Alt-Backend-Token", userToken)
			if rt.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.Equal(t, http.StatusForbidden, rec.Code)
		})
	}
}

type rejectingCSRFUsecase struct{}

func (rejectingCSRFUsecase) GenerateToken(context.Context) (string, error) {
	return "", nil
}

func (rejectingCSRFUsecase) ValidateToken(context.Context, string) (bool, error) {
	return false, nil
}

func TestSovereignAdminRoutes_Admin_POSTExemptFromInMemoryCSRFAndRegistered(t *testing.T) {
	logger.InitLogger()
	adminToken := signRESTTestToken(t, domain.UserRoleAdmin)

	e := echo.New()
	e.Use(echomiddleware.Recover())
	// JWT-authenticated /v1/dashboard/sovereign/* POST routes must not be
	// blocked by alt-backend's in-memory CSRF store (browser CSRF is verified
	// by SvelteKit double-submit cookie on /api/admin/knowledge-home/sovereign).
	e.Use(middleware_custom.CSRFMiddleware(rejectingCSRFUsecase{}))
	v1 := e.Group("/v1")
	registerDashboardRoutes(v1, &di.ApplicationComponents{}, testAuthCfg())

	t.Run("GET /v1/dashboard/sovereign/* routes are registered for admin", func(t *testing.T) {
		for _, rt := range sovereignAdminRoutesTable {
			if rt.method != http.MethodGet {
				continue
			}
			req := httptest.NewRequestWithContext(t.Context(), rt.method, rt.target, nil)
			req.Header.Set("X-Alt-Backend-Token", adminToken)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)

			assert.NotEqual(t, http.StatusNotFound, rec.Code, "%s must be registered", rt.name)
		}
	})

	t.Run("POST /v1/dashboard/sovereign/retention/run rejects malformed JSON with 400", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/dashboard/sovereign/retention/run", strings.NewReader(`{not-json`))
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("POST /v1/dashboard/sovereign/snapshots/create is routed and not rejected by CSRF or 404", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/dashboard/sovereign/snapshots/create", nil)
		req.Header.Set("X-Alt-Backend-Token", adminToken)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)

		assert.NotEqual(t, http.StatusForbidden, rec.Code, "JWT-authenticated sovereign admin POST must be exempt from in-memory CSRF")
		assert.NotEqual(t, http.StatusNotFound, rec.Code, "POST /v1/dashboard/sovereign/snapshots/create must be registered")
	})
}
