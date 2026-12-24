package coordinator

import (
	"errors"
	"reflect"
	"testing"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/esstatus"
	elasticsearchsdk "github.com/myrteametrics/myrtea-sdk/v5/elasticsearch"
	"github.com/myrteametrics/myrtea-sdk/v5/modeler"
)

func TestNilInstanceIsSafe(t *testing.T) {
	var instance *Instance
	if instance.LogicalIndex("model") != nil {
		t.Error("a nil instance must not return a logical index")
	}
	if len(instance.PendingModels()) != 0 || len(instance.GetLogicalIndices()) != 0 {
		t.Error("a nil instance must have no models")
	}
}

func TestNewInstanceKeepsModelsPending(t *testing.T) {
	instance := NewInstance("myrtea", map[int64]modeler.Model{
		1: {ID: 1, Name: "b"},
		2: {ID: 2, Name: "a"},
	})
	if GetInstance() != instance {
		t.Fatal("NewInstance must register the global instance")
	}
	if instance.Initialized {
		t.Error("an instance with pending models must not be initialized")
	}
	if got := instance.PendingModels(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("unexpected pending models %v", got)
	}
	if instance.LogicalIndex("a") != nil {
		t.Error("a pending model must not have a logical index")
	}

	if !NewInstance("myrtea", nil).Initialized {
		t.Error("an instance without model must be initialized")
	}
}

func TestInitPendingUnknownRollmode(t *testing.T) {
	instance := NewInstance("myrtea", map[int64]modeler.Model{1: {ID: 1, Name: "a"}})
	initialized, err := instance.InitPendingLogicalIndices()
	if err != nil {
		t.Fatal(err)
	}
	if len(initialized) != 0 || instance.LogicalIndex("a") != nil {
		t.Error("a model with an unknown rollmode must not get a logical index")
	}
	if len(instance.PendingModels()) != 0 || !instance.Initialized {
		t.Error("a model with an unknown rollmode must not stay pending")
	}
}

func TestInitPendingWithUnreachableElasticsearch(t *testing.T) {
	if err := elasticsearchsdk.ReplaceGlobals(elasticsearch.Config{
		Addresses:  []string{"http://127.0.0.1:1"},
		MaxRetries: 1,
	}); err != nil {
		t.Fatal(err)
	}

	models := map[int64]modeler.Model{
		1: {ID: 1, Name: "cron", ElasticsearchOptions: modeler.ElasticsearchOptions{
			Rollmode: modeler.RollmodeSettings{Type: modeler.RollmodeCron}, Rollcron: "0 0 * * *"}},
		2: {ID: 2, Name: "timebased", ElasticsearchOptions: modeler.ElasticsearchOptions{
			Rollmode: modeler.RollmodeSettings{Type: modeler.RollmodeTimeBased,
				Timebased: &modeler.TimebasedSettings{Interval: modeler.Daily}}, Rollcron: "0 0 * * *"}},
	}
	err := InitInstance("myrtea", models)
	if err == nil {
		t.Fatal("the initialisation must fail when Elasticsearch is unreachable")
	}
	instance := GetInstance()
	if instance == nil {
		t.Fatal("the instance must be created even when the initialisation fails")
	}
	if got := instance.PendingModels(); !reflect.DeepEqual(got, []string{"cron", "timebased"}) {
		t.Errorf("unexpected pending models %v", got)
	}
	if instance.LogicalIndex("cron") != nil || instance.LogicalIndex("timebased") != nil {
		t.Error("the models which failed must not have a logical index")
	}
}

func TestTimeBasedCronsSkipWhenUnavailable(t *testing.T) {
	monitor := esstatus.NewMonitor(nil, 0, 1)
	monitor.Record(errors.New("down"))
	defer esstatus.ReplaceGlobals(monitor)()

	logicalIndex := &LogicalIndexTimeBased{
		Name:        "myrtea-model",
		LiveIndices: []string{"myrtea-model-2024-11-01"},
		Model: modeler.Model{ElasticsearchOptions: modeler.ElasticsearchOptions{
			EnablePurge: true,
			Rollmode: modeler.RollmodeSettings{Type: modeler.RollmodeTimeBased,
				Timebased: &modeler.TimebasedSettings{Interval: modeler.Daily}}}},
	}
	// neither of them must contact Elasticsearch (the global client may be unusable) nor drop the known indices
	logicalIndex.FetchIndices()
	logicalIndex.purge()
	if !reflect.DeepEqual(logicalIndex.LiveIndices, []string{"myrtea-model-2024-11-01"}) {
		t.Errorf("the live indices must be kept while Elasticsearch is unavailable, got %v", logicalIndex.LiveIndices)
	}

	cronIndex := &LogicalIndexCron{Name: "myrtea-model"}
	cronIndex.rollover() // must return without using the (nil) cron or Elasticsearch
}

func TestRefreshPendingModels(t *testing.T) {
	instance := NewInstance("myrtea", map[int64]modeler.Model{
		1: {ID: 1, Name: "kept"},
		2: {ID: 2, Name: "deleted"},
		3: {ID: 3, Name: "renamed"},
		5: {ID: 5, Name: "reused"},
		4: {ID: 4, Name: "unreadable"},
	})
	current := map[int64]modeler.Model{
		1: {ID: 1, Name: "kept", Synonyms: []string{"updated"}},
		3: {ID: 3, Name: "renamed-now"},
		5: {ID: 5, Name: "new-model-reusing-the-id"},
	}
	instance.RefreshPendingModels(func(id int64) (modeler.Model, bool, error) {
		if id == 4 {
			return modeler.Model{}, false, errors.New("postgres down")
		}
		model, found := current[id]
		return model, found, nil
	})

	if got := instance.PendingModels(); !reflect.DeepEqual(got, []string{"kept", "unreadable"}) {
		t.Errorf("unexpected pending models %v", got)
	}
	if got := instance.pending["kept"].Synonyms; !reflect.DeepEqual(got, []string{"updated"}) {
		t.Errorf("the pending model must take its current definition, got %v", got)
	}

	instance.RefreshPendingModels(func(int64) (modeler.Model, bool, error) { return modeler.Model{}, false, nil })
	if len(instance.PendingModels()) != 0 || !instance.Initialized {
		t.Error("an instance whose pending models were all deleted must be initialized")
	}
}
