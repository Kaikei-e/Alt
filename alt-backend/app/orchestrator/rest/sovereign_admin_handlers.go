package rest

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/labstack/echo/v5"

	"alt/orchestrator/rest/resterr"
	"alt/orchestrator/usecase/sovereign_admin_usecase"
)

func registerSovereignAdminRoutes(dashboard *echo.Group, usecase *sovereign_admin_usecase.SovereignAdminUsecase) {
	sovereign := dashboard.Group("/sovereign")
	sovereign.GET("/storage/stats", handleSovereignStorageStats(usecase))
	sovereign.GET("/snapshots/list", handleSovereignListSnapshots(usecase))
	sovereign.GET("/snapshots/latest", handleSovereignLatestSnapshot(usecase))
	sovereign.POST("/snapshots/create", handleSovereignCreateSnapshot(usecase))
	sovereign.GET("/retention/status", handleSovereignRetentionStatus(usecase))
	sovereign.GET("/retention/eligible", handleSovereignEligiblePartitions(usecase))
	sovereign.POST("/retention/run", handleSovereignRunRetention(usecase))
}

func writeSovereignJSON(c *echo.Context, data []byte) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.Blob(http.StatusOK, "application/json", data)
}

func handleSovereignStorageStats(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		data, err := usecase.GetStorageStats(c.Request().Context())
		if err != nil {
			return resterr.HandleError(c, err, "SovereignStorageStats")
		}
		return writeSovereignJSON(c, data)
	}
}

func handleSovereignListSnapshots(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		data, err := usecase.ListSnapshots(c.Request().Context())
		if err != nil {
			return resterr.HandleError(c, err, "SovereignListSnapshots")
		}
		return writeSovereignJSON(c, data)
	}
}

func handleSovereignLatestSnapshot(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		data, err := usecase.GetLatestSnapshot(c.Request().Context())
		if err != nil {
			return resterr.HandleError(c, err, "SovereignLatestSnapshot")
		}
		return writeSovereignJSON(c, data)
	}
}

func handleSovereignCreateSnapshot(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		data, err := usecase.CreateSnapshot(c.Request().Context())
		if err != nil {
			return resterr.HandleError(c, err, "SovereignCreateSnapshot")
		}
		return writeSovereignJSON(c, data)
	}
}

func handleSovereignRetentionStatus(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		data, err := usecase.GetRetentionStatus(c.Request().Context())
		if err != nil {
			return resterr.HandleError(c, err, "SovereignRetentionStatus")
		}
		return writeSovereignJSON(c, data)
	}
}

func handleSovereignEligiblePartitions(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		data, err := usecase.GetEligiblePartitions(c.Request().Context())
		if err != nil {
			return resterr.HandleError(c, err, "SovereignEligiblePartitions")
		}
		return writeSovereignJSON(c, data)
	}
}

type sovereignRetentionRunRequest struct {
	DryRun *bool `json:"dry_run"`
}

func handleSovereignRunRetention(usecase *sovereign_admin_usecase.SovereignAdminUsecase) echo.HandlerFunc {
	return func(c *echo.Context) error {
		var req sovereignRetentionRunRequest
		if c.Request().Body != nil {
			if err := json.NewDecoder(c.Request().Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				return resterr.HandleValidationError(c, "invalid request body", "body", "")
			}
		}

		// Default to dry-run when the field is omitted so an empty body cannot
		// trigger a destructive archive run.
		dryRun := true
		if req.DryRun != nil {
			dryRun = *req.DryRun
		}

		data, err := usecase.RunRetention(c.Request().Context(), dryRun)
		if err != nil {
			return resterr.HandleError(c, err, "SovereignRunRetention")
		}
		return writeSovereignJSON(c, data)
	}
}
