package scheduler

import (
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	"go.uber.org/zap"
)

// RequiresElasticsearch reports whether a job cannot run without Elasticsearch
func RequiresElasticsearch(job InternalJob) bool {
	switch job.(type) {
	case FactCalculationJob, *FactCalculationJob, ElasticDocPurgeJob, *ElasticDocPurgeJob:
		return true
	}
	return false
}

// skipWithoutElasticsearch returns true, and logs the skip, when Elasticsearch is unavailable.
// It must be called before the job is registered as running, so that a skipped run leaves nothing behind and the
// next run starts normally once Elasticsearch is back.
func skipWithoutElasticsearch(job string, scheduleID int64, factIDs []int64) bool {
	if esstatus.M().Available() {
		return false
	}
	zap.L().Info("Skipping the job because Elasticsearch is unavailable", zap.String("job", job),
		zap.Int64("scheduleID", scheduleID), zap.Int64s("factIds", factIDs))
	return true
}
