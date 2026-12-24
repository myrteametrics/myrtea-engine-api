package scheduler

import (
	"testing"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/tests"
	calendar2 "github.com/myrteametrics/myrtea-engine-api/v5/pkg/calendar"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/fact"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/history"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	situation2 "github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-sdk/v5/engine"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// externalFactRepository returns a single fact; the other methods are not used by ReceiveAndPersistFacts
type externalFactRepository struct {
	fact.Repository
	f engine.Fact
}

func (r externalFactRepository) Get(id int64) (engine.Fact, bool, error) {
	return r.f, id == r.f.ID, nil
}

// externalSituationRepository returns a single standard situation, and fails the test if an instance is looked up
type externalSituationRepository struct {
	situation2.Repository
	t *testing.T
	s situation2.Situation
}

func (r externalSituationRepository) Get(id int64, _ ...bool) (situation2.Situation, bool, error) {
	return r.s, id == r.s.ID, nil
}

func (r externalSituationRepository) GetSituationsByFactID(int64, bool, time.Time, ...bool) ([]situation2.Situation, error) {
	return []situation2.Situation{r.s}, nil
}

func (r externalSituationRepository) GetTemplateInstance(instanceID int64, _ ...bool) (situation2.TemplateInstance, bool, error) {
	r.t.Errorf("no instance must be looked up for a standard situation (instance %d)", instanceID)
	return situation2.TemplateInstance{}, false, nil
}

func TestReceiveAndPersistFactsStandardSituation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping postgresql test in short mode")
	}
	db := tests.DBClient(t)
	tests.DBExec(db, tests.FactHistoryDropTableV1, t, true)
	tests.DBExec(db, tests.FactHistoryTableV1, t, true)
	defer tests.DBExec(db, tests.FactHistoryDropTableV1, t, true)
	defer history.ReplaceGlobals(history.New(db))()

	calendar2.InitUnitTest() // the situation has no calendar: it is always within its period
	f := engine.Fact{ID: 10, Name: "external fact"}
	s := situation2.Situation{ID: 20, Name: "standard situation", Facts: []int64{f.ID}}
	defer fact.ReplaceGlobals(externalFactRepository{f: f})()
	defer situation2.ReplaceGlobals(externalSituationRepository{t: t, s: s})()

	core, logs := observer.New(zap.WarnLevel)
	defer zap.ReplaceGlobals(zap.New(core))()

	ts := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	value := reader.Item{Aggs: map[string]*reader.ItemAgg{"doc_count": {Value: 3.0}}}

	for _, instanceID := range []int64{0, 42} {
		logs.TakeAll()
		situations, err := ReceiveAndPersistFacts([]ExternalAggregate{
			{FactID: f.ID, SituationID: s.ID, SituationInstanceID: instanceID, Time: ts, Value: value},
		})
		if err != nil {
			t.Fatalf("instance %d: %v", instanceID, err)
		}

		record, ok := situations["20-0"]
		if !ok || len(situations) != 1 {
			t.Fatalf("instance %d: expected the standard situation 20-0 to be updated, got %+v", instanceID, situations)
		}
		if record.SituationInstanceID != 0 || len(record.HistoryFacts) != 1 || record.HistoryFacts[0].FactID != f.ID {
			t.Errorf("instance %d: unexpected situation record %+v", instanceID, record)
		}

		warnings := logs.FilterMessage("ReceiveAndPersistFacts situationInstanceId ignored, the situation is not a template").Len()
		if instanceID == 0 && warnings != 0 {
			t.Errorf("no warning expected without situationInstanceId, got %d", warnings)
		}
		if instanceID != 0 && warnings != 1 {
			t.Errorf("expected a warning for the ignored situationInstanceId %d, got %d", instanceID, warnings)
		}
	}
}
