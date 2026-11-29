package scheduler

import (
	"errors"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
)

func TestRequiresElasticsearch(t *testing.T) {
	jobs := map[string]struct {
		job      InternalJob
		expected bool
	}{
		"fact":              {FactCalculationJob{}, true},
		"fact pointer":      {&FactCalculationJob{}, true},
		"elastic_doc_purge": {ElasticDocPurgeJob{}, true},
		"compact":           {CompactHistoryJob{}, false},
		"purge":             {PurgeHistoryJob{}, false},
	}
	for name, tt := range jobs {
		if got := RequiresElasticsearch(tt.job); got != tt.expected {
			t.Errorf("%s: got %v, expected %v", name, got, tt.expected)
		}
	}
}

// The jobs needing Elasticsearch skip their run while it is unavailable, without being registered as running
// (and without touching anything else: the repositories, calendars and rule engine are not initialised here).
func TestJobsSkipWhenElasticsearchUnavailable(t *testing.T) {
	monitor := esstatus.NewMonitor(nil, 0, 1)
	monitor.Record(errors.New("connection refused"))
	defer esstatus.ReplaceGlobals(monitor)()

	s := NewScheduler()
	defer ReplaceGlobals(s)()

	FactCalculationJob{ScheduleID: 1, FactIds: []int64{1}}.Run()
	FactCalculationJob{ScheduleID: 2, FactIds: []int64{1}, From: "-1d"}.Run()
	FactRecalculationJob{ScheduleID: 3, FactIds: []int64{1}, From: "-1d"}.Run()
	ElasticDocPurgeJob{ScheduleID: 4, FactIds: []int64{1}}.Run()

	for id := int64(1); id <= 4; id++ {
		if s.ExistingRunningJob(id) {
			t.Errorf("the skipped job %d must not stay registered as running", id)
		}
	}
}
