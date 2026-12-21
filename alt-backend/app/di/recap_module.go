package di

import (
	"alt/orchestrator/driver/recap_job_driver"
	"alt/orchestrator/gateway/dashboard_gateway"
	"alt/orchestrator/gateway/recap_gateway"
	dashboard_usecase "alt/orchestrator/usecase/dashboard"
	"alt/orchestrator/usecase/recap_usecase"
)

// RecapModule holds cmd/backend's recap-domain components.
//
// RecapArticlesUsecase is not among them: it backs
// DataHubService/ListRecapArticles, which cmd/datahub serves. Building
// it here as well would give the backend a second, independently configured
// reader of the same table that no backend handler ever calls.
type RecapModule struct {
	RecapGateway            *recap_gateway.RecapGateway
	RecapUsecase            *recap_usecase.RecapUsecase
	GetRecapJobsUsecase     dashboard_usecase.GetRecapJobsUsecase
	DashboardMetricsUsecase *dashboard_usecase.DashboardMetricsUsecase
}

func newRecapModule(infra *InfraModule) *RecapModule {
	cfg := infra.Config

	// Recap summary
	recapGw := recap_gateway.NewRecapGatewayWithConfig(infra.RecapWorkerHTTPClient, cfg.Recap.WorkerURL)
	recapUC := recap_usecase.NewRecapUsecase(recapGw, infra.SearchIndexerDriver)

	// Dashboard recap jobs
	recapJobDriver := recap_job_driver.NewDriverWithClient(cfg.Recap.WorkerURL, infra.RecapWorkerHTTPClient)
	recapJobGw := recap_gateway.NewRecapJobGateway(recapJobDriver)
	getRecapJobsUC := dashboard_usecase.NewGetRecapJobsUsecase(recapJobGw)

	// Dashboard metrics
	dashboardGw := dashboard_gateway.NewDashboardGatewayWithConfig(infra.RecapWorkerHTTPClient, cfg.Recap.WorkerURL)
	dashboardMetricsUC := dashboard_usecase.NewDashboardMetricsUsecase(dashboardGw)

	return &RecapModule{
		RecapGateway:            recapGw,
		RecapUsecase:            recapUC,
		GetRecapJobsUsecase:     getRecapJobsUC,
		DashboardMetricsUsecase: dashboardMetricsUC,
	}
}
