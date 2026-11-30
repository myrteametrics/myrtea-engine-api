package app

import (
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esclient"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

// initElasticsearch builds the Elasticsearch client and starts the monitoring of its availability.
// It never fails: when Elasticsearch is unreachable, the engine starts with the features depending on it disabled.
func initElasticsearch() {
	esclient.Init()

	monitor := esstatus.NewMonitor(esclient.Ping,
		viper.GetDuration("ELASTICSEARCH_HEALTHCHECK_TIMEOUT"),
		viper.GetInt("ELASTICSEARCH_HEALTHCHECK_FAILURE_THRESHOLD"))
	esstatus.ReplaceGlobals(monitor)

	if status := monitor.Check(); !status.Available {
		zap.L().Warn("Starting without Elasticsearch, the features depending on it are disabled until it is reachable",
			zap.String("error", status.LastError))
	}
	monitor.Start(viper.GetDuration("ELASTICSEARCH_HEALTHCHECK_INTERVAL"))
}

func stopElasticsearch() {
	esstatus.M().Stop()
}
