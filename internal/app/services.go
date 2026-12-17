package app

import (
	"errors"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/config/confighistory"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/config/connectorconfig"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/export"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/security/apikey"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/tag"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/calendar"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/config/esconfig"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/email"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/email/template"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/fact"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/functionalsituation"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/roles"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/users"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/externalconfig"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/variablesconfig"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/connector"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/coordinator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/explainer/action"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/explainer/draft"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/explainer/issues"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/explainer/rootcause"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/modeler"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/notifier"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/notifier/notification"
	oidcAuth "github.com/myrteametrics/myrtea-engine-api/v5/internal/router/oidc"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/rule"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/scheduler"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/search"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/tasker"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/history"
	"github.com/myrteametrics/myrtea-sdk/v5/postgres"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// InitializeRepositories initialize all myrtea Postgresql repositories
func initRepositories() {
	dbClient := postgres.DB()
	users.ReplaceGlobals(users.NewPostgresRepository(dbClient))
	roles.ReplaceGlobals(roles.NewPostgresRepository(dbClient))
	permissions.ReplaceGlobals(permissions.NewPostgresRepository(dbClient))
	fact.ReplaceGlobals(fact.NewPostgresRepository(dbClient))
	situation.ReplaceGlobals(situation.NewPostgresRepository(dbClient))
	scheduler.ReplaceGlobalRepository(scheduler.NewPostgresRepository(dbClient))
	scheduler.ReplaceGlobalJobBoostManager(scheduler.NewJobBoostManager())
	notification.ReplaceGlobals(notification.NewPostgresRepository(dbClient))
	issues.ReplaceGlobals(issues.NewPostgresRepository(dbClient))
	rootcause.ReplaceGlobals(rootcause.NewPostgresRepository(dbClient))
	action.ReplaceGlobals(action.NewPostgresRepository(dbClient))
	draft.ReplaceGlobals(draft.NewPostgresRepository(dbClient))
	search.ReplaceGlobals(search.NewPostgresRepository(dbClient))
	calendar.ReplaceGlobals(calendar.NewPostgresRepository(dbClient))
	connector.ReplaceGlobals(connector.NewPostgresRepository(dbClient))
	rule.ReplaceGlobals(rule.NewPostgresRepository(dbClient))
	modeler.ReplaceGlobals(modeler.NewPostgresRepository(dbClient))
	tag.ReplaceGlobals(tag.NewPostgresRepository(dbClient))
	functionalsituation.ReplaceGlobals(functionalsituation.NewPostgresRepository(dbClient))

	// Configs
	externalconfig.ReplaceGlobals(externalconfig.NewPostgresRepository(dbClient))
	connectorconfig.ReplaceGlobals(connectorconfig.NewPostgresRepository(dbClient))
	esconfig.ReplaceGlobals(esconfig.NewPostgresRepository(dbClient))
	history.ReplaceGlobals(history.New(dbClient))
	variablesconfig.ReplaceGlobals(variablesconfig.NewPostgresRepository(dbClient))
	apikey.ReplaceGlobals(apikey.NewPostgresRepository(dbClient))
	confighistory.ReplaceGlobals(confighistory.NewPostgresRepository(dbClient))
	template.InitRepository(dbClient)
}

func initServices() {
	initCoordinator()
	initNotifier()
	initScheduler()
	initTasker()
	initCalendars()
	initEmailSender()
	initOidcAuthentication()
}

func stopServices() {
	close(_stopLogicalIndicesInit)
	stopElasticsearch()
	tasker.T().StopBatchProcessor()
	scheduler.S().C.Stop()
	scheduler.JBM().Stop()
}

func initNotifier() {
	notificationLifetime := viper.GetDuration("NOTIFICATION_LIFETIME")
	handler := notification.NewHandler(notificationLifetime)
	handler.RegisterNotificationType(notification.MockNotification{})
	handler.RegisterNotificationType(export.ExportNotification{})
	notification.ReplaceHandlerGlobals(handler)
	notifier.ReplaceGlobals(notifier.NewNotifier())
}

func initScheduler() {
	scheduler.ReplaceGlobals(scheduler.NewScheduler())
	err := scheduler.S().Init()
	if err != nil {
		zap.L().Error("Couldn't init fact scheduler", zap.Error(err))
	} else {
		if viper.GetBool("ENABLE_CRONS_ON_START") {
			scheduler.S().C.Start()
		}
	}
}
func initTasker() {
	tasker.ReplaceGlobals(tasker.NewTasker())
	tasker.T().StartBatchProcessor()
}

func initCalendars() {
	calendar.Init()
}

func initCoordinator() {
	zap.L().Info("Initialize Coordinator...")

	instanceName := viper.GetString("INSTANCE_NAME")
	models, err := modeler.R().GetAll()
	if err != nil {
		zap.L().Error("Fetching model", zap.Error(err))
		coordinator.NewInstance(instanceName, nil)
		return
	}

	if !esstatus.M().Available() {
		instance := coordinator.NewInstance(instanceName, models)
		zap.L().Warn("Elasticsearch is unavailable, the logical indices of the models will be initialised when it is reachable",
			zap.Strings("models", instance.PendingModels()))
		go initPendingLogicalIndices(_stopLogicalIndicesInit)
		return
	}

	err = coordinator.InitInstance(instanceName, models)
	if err != nil {
		zap.L().Error("Initialization of coordinator master, the logical indices of some models will be initialised later",
			zap.Error(err), zap.Strings("models", coordinator.GetInstance().PendingModels()))
	}
	startLogicalIndicesCrons(maps.Values(coordinator.GetInstance().GetLogicalIndices()))
	if err != nil {
		go initPendingLogicalIndices(_stopLogicalIndicesInit)
	}
}

// _stopLogicalIndicesInit stops the routine initialising the logical indices left pending at start-up
var _stopLogicalIndicesInit = make(chan struct{})

// initPendingLogicalIndices initialises the logical indices of the models which could not be initialised at
// start-up (Elasticsearch unreachable) and starts their crons. While Elasticsearch is unavailable, it waits for it to
// come back; when it is available but the initialisation fails, it retries with an exponential backoff.
func initPendingLogicalIndices(stop <-chan struct{}) {
	instance := coordinator.GetInstance()
	minBackoff := 5 * time.Second
	maxBackoff := viper.GetDuration("ELASTICSEARCH_INIT_RETRY_MAX_BACKOFF")
	if maxBackoff < minBackoff {
		maxBackoff = minBackoff
	}
	backoff := minBackoff

	for len(instance.PendingModels()) > 0 {
		select {
		case <-stop:
			return
		case <-esstatus.M().AvailableChan():
		}

		// the models may have been changed or deleted while Elasticsearch was unavailable
		instance.RefreshPendingModels(modeler.R().Get)
		if len(instance.PendingModels()) == 0 {
			zap.L().Info("No pending logical index left to initialize")
			return
		}

		zap.L().Info("Initializing the pending logical indices", zap.Strings("models", instance.PendingModels()))
		initialized, err := instance.InitPendingLogicalIndices()
		startLogicalIndicesCrons(slices.Values(initialized))
		if err == nil {
			zap.L().Info("All the logical indices are initialized")
			return
		}

		if status := esstatus.M().Check(); !status.Available {
			zap.L().Warn("Some logical indices could not be initialized, retrying when Elasticsearch is back",
				zap.Error(err), zap.Strings("models", instance.PendingModels()))
			backoff = minBackoff
			continue
		}
		zap.L().Warn("Some logical indices could not be initialized, retrying later", zap.Error(err),
			zap.Strings("models", instance.PendingModels()), zap.Duration("retryIn", backoff))
		select {
		case <-stop:
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func startLogicalIndicesCrons(logicalIndices iter.Seq[coordinator.LogicalIndex]) {
	if !viper.GetBool("ENABLE_CRONS_ON_START") {
		return
	}
	for li := range logicalIndices {
		cron := li.GetCron()
		if cron != nil {
			cron.Start()
		}
	}
}

func initEmailSender() {
	username := viper.GetString("SMTP_USERNAME")
	password := viper.GetString("SMTP_PASSWORD")
	host := viper.GetString("SMTP_HOST")
	port := viper.GetString("SMTP_PORT")
	email.InitSender(username, password, host, port)
}

func initOidcAuthentication() {
	authenticationMode := viper.GetString("AUTHENTICATION_MODE")

	if authenticationMode == "OIDC" {
		oidcIssuerUrl := viper.GetString("AUTHENTICATION_OIDC_ISSUER_URL")
		oidcClientID := viper.GetString("AUTHENTICATION_OIDC_CLIENT_ID")
		oidcClientSecret := viper.GetString("AUTHENTICATION_OIDC_CLIENT_SECRET")
		oidcRedirectURL := viper.GetString("AUTHENTICATION_OIDC_REDIRECT_URL")
		scopesString := viper.GetString("AUTHENTICATION_OIDC_SCOPES")
		oidcScopes := strings.Split(scopesString, ",")

		if oidcIssuerUrl == "" || oidcClientID == "" || oidcClientSecret == "" || oidcRedirectURL == "" || scopesString == "" {
			zap.L().Info("OIDC initialization failed, automatically falling back to Basic authentication.", zap.Error(errors.New("Missing OIDC configuration")))
			viper.Set("AUTHENTICATION_MODE", "BASIC")
			return
		}

		err := oidcAuth.InitOidc(oidcIssuerUrl, oidcClientID, oidcClientSecret, oidcRedirectURL, oidcScopes)

		if err != nil {
			zap.L().Info("OIDC initialization failed, automatically falling back to Basic authentication.", zap.Error(err))
			viper.Set("AUTHENTICATION_MODE", "BASIC")
		}
	}

}
