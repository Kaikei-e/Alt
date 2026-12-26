package di

import (
	"alt/orchestrator/driver/csrf_token_driver"
	"alt/orchestrator/gateway/csrf_token_gateway"
	"alt/orchestrator/gateway/opml_gateway"
	"alt/orchestrator/port/subscription_port"
	"alt/orchestrator/usecase/csrf_token_usecase"
	"alt/orchestrator/usecase/opml_usecase"
	"alt/orchestrator/usecase/subscription_usecase"
)

// SubscriptionModule holds subscription, OPML, and CSRF components.
type SubscriptionModule struct {
	// Subscription usecases
	ListSubscriptionsUsecase       *subscription_usecase.ListSubscriptionsUsecase
	SubscribeUsecase               *subscription_usecase.SubscribeUsecase
	UnsubscribeUsecase             *subscription_usecase.UnsubscribeUsecase
	SetSubscriptionDailyCapUsecase *subscription_usecase.SetSubscriptionDailyCapUsecase

	// OPML usecases
	ExportOPMLUsecase *opml_usecase.ExportOPMLUsecase
	ImportOPMLUsecase *opml_usecase.ImportOPMLUsecase

	// CSRF usecase
	CSRFTokenUsecase *csrf_token_usecase.CSRFTokenUsecase

	// Gateway exposed for cross-module wiring. It is the alt-data-hub read
	// state gateway itself since ADR-000954 Wave 3 batch 4: the wrapper that
	// used to sit here forwarded three methods unchanged and held a database
	// pool, and neither is left to do.
	SubscriptionGateway subscription_port.SubscriptionPort
}

func newSubscriptionModule(infra *InfraModule) *SubscriptionModule {
	// Subscription (capability catalog §2.I W3-I6 / W3-I7 / W3-I8)
	subscriptionGw := infra.ReadStateGateway
	listSubscriptionsUC := subscription_usecase.NewListSubscriptionsUsecase(subscriptionGw)
	subscribeUC := subscription_usecase.NewSubscribeUsecase(subscriptionGw)
	unsubscribeUC := subscription_usecase.NewUnsubscribeUsecase(subscriptionGw)
	setSubscriptionDailyCapUC := subscription_usecase.NewSetSubscriptionDailyCapUsecase(subscriptionGw)

	// OPML
	// OPML export used to build its SQL in the gateway and issue it through
	// AltDBRepository.GetPool(); with the table owned by alt-data-hub there is
	// no pool to reach for (capability catalog §4-7).
	opmlExportGw := opml_gateway.NewExportGateway(infra.FeedLinkGateway)
	opmlImportGw := opml_gateway.NewImportGateway(infra.FeedLinkGateway, subscriptionGw)
	exportOPMLUC := opml_usecase.NewExportOPMLUsecase(opmlExportGw)
	importOPMLUC := opml_usecase.NewImportOPMLUsecase(opmlImportGw)

	// CSRF token
	csrfTokenDrv := csrf_token_driver.NewInMemoryCSRFTokenDriver()
	csrfTokenGw := csrf_token_gateway.NewCSRFTokenGateway(csrfTokenDrv)
	csrfTokenUC := csrf_token_usecase.NewCSRFTokenUsecase(csrfTokenGw)

	return &SubscriptionModule{
		ListSubscriptionsUsecase:       listSubscriptionsUC,
		SubscribeUsecase:               subscribeUC,
		UnsubscribeUsecase:             unsubscribeUC,
		SetSubscriptionDailyCapUsecase: setSubscriptionDailyCapUC,
		ExportOPMLUsecase:              exportOPMLUC,
		ImportOPMLUsecase:              importOPMLUC,
		CSRFTokenUsecase:               csrfTokenUC,
		SubscriptionGateway:            subscriptionGw,
	}
}
