package history

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-sdk/v5/expression"
)

// fakeSituationRepository serves situations and instances from memory; the methods the tests do not use are not implemented
type fakeSituationRepository struct {
	situation.Repository
	situations map[int64]situation.Situation
	instances  map[int64]situation.TemplateInstance
}

func (r fakeSituationRepository) Get(id int64, _ ...bool) (situation.Situation, bool, error) {
	s, found := r.situations[id]
	return s, found, nil
}

func (r fakeSituationRepository) GetTemplateInstance(id int64, _ ...bool) (situation.TemplateInstance, bool, error) {
	si, found := r.instances[id]
	return si, found, nil
}

func lastFactResults(results map[int64]HistoryFactsV4) LastFactResultReader {
	return func(situationID int64, instanceID int64, factID int64) (HistoryFactsV4, bool, error) {
		result, found := results[factID]
		if found && (result.SituationID != situationID || result.SituationInstanceID != instanceID) {
			return HistoryFactsV4{}, false, errors.New("unexpected situation instance")
		}
		return result, found, nil
	}
}

func TestBuildKnowledgeBasePreview(t *testing.T) {
	defer situation.ReplaceGlobals(fakeSituationRepository{
		situations: map[int64]situation.Situation{
			1: {
				ID: 1, IsTemplate: true, Facts: []int64{10, 11},
				// The repository returns evaluated parameters
				Parameters: map[string]interface{}{"threshold": 5.0, "label": "situation"},
				ExpressionFacts: []situation.ExpressionFact{
					{Name: "ratio", Expression: "orders.aggs.doc_count.value / threshold"},
					{Name: "double", Expression: "ratio * 2"},
					{Name: "broken", Expression: "unknown > 1"},
					{Name: "infinite", Expression: "1 / 0"},
				},
			},
		},
		instances: map[int64]situation.TemplateInstance{
			2: {ID: 2, SituationID: 1, Parameters: map[string]interface{}{"label": "instance"}},
		},
	})()

	factTs := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	readLastFact := lastFactResults(map[int64]HistoryFactsV4{
		10: {ID: 100, FactID: 10, FactName: "orders", SituationID: 1, SituationInstanceID: 2, Ts: factTs,
			Result: reader.Item{Aggs: map[string]*reader.ItemAgg{"doc_count": {Value: 20.0}}}},
	})
	ts := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	globals := map[string]interface{}{"global_site": "Lyon", "label": "global"}

	preview, err := BuildKnowledgeBasePreview(1, 2, ts, readLastFact, globals)
	if err != nil {
		t.Fatal(err)
	}

	orders := map[string]interface{}{"aggs": map[string]interface{}{"doc_count": map[string]interface{}{"value": 20.0}}}
	if !reflect.DeepEqual(preview.Facts, map[string]interface{}{"orders": orders}) {
		t.Errorf("unexpected facts: %v", preview.Facts)
	}
	expectedSources := []KnowledgeBaseFactSource{
		{FactID: 10, FactName: "orders", Found: true, Ts: &factTs},
		{FactID: 11},
	}
	if !reflect.DeepEqual(preview.FactSources, expectedSources) {
		t.Errorf("unexpected fact sources: %+v", preview.FactSources)
	}
	if !reflect.DeepEqual(preview.Parameters, map[string]interface{}{"threshold": 5.0, "label": "instance"}) {
		t.Errorf("instance parameters must override the situation ones: %v", preview.Parameters)
	}
	if !reflect.DeepEqual(preview.DateKeywords, expression.GetDateKeywords(ts)) {
		t.Errorf("date keywords must be computed at ts: %v", preview.DateKeywords)
	}
	// Each expression fact sees the previous ones; failing and invalid numbers are left out
	if !reflect.DeepEqual(preview.ExpressionFacts, map[string]interface{}{"ratio": 4.0, "double": 8.0}) {
		t.Errorf("unexpected expression facts: %v", preview.ExpressionFacts)
	}

	expected := map[string]interface{}{
		"orders":      orders,
		"threshold":   5.0,
		"label":       "instance", // the knowledge base wins over a global variable
		"ratio":       4.0,
		"double":      8.0,
		"global_site": "Lyon",
	}
	for key, value := range expression.GetDateKeywords(ts) {
		expected[key] = value
	}
	if !reflect.DeepEqual(preview.KnowledgeBase, expected) {
		t.Errorf("unexpected knowledge base:\n got %v\nwant %v", preview.KnowledgeBase, expected)
	}
	if preview.SituationID != 1 || preview.SituationInstanceID != 2 || !preview.Ts.Equal(ts) {
		t.Errorf("unexpected identification: %+v", preview)
	}
}

func TestBuildKnowledgeBasePreviewWithoutGlobals(t *testing.T) {
	defer situation.ReplaceGlobals(fakeSituationRepository{
		situations: map[int64]situation.Situation{3: {ID: 3, Parameters: map[string]interface{}{}}},
	})()

	preview, err := BuildKnowledgeBasePreview(3, 0, time.Now(), lastFactResults(nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if preview.GlobalVariables != nil {
		t.Errorf("global variables must be left out: %v", preview.GlobalVariables)
	}
	if _, found := preview.KnowledgeBase["now"]; !found || len(preview.KnowledgeBase) != len(preview.DateKeywords) {
		t.Errorf("unexpected knowledge base: %v", preview.KnowledgeBase)
	}
}

func TestBuildKnowledgeBasePreviewErrors(t *testing.T) {
	defer situation.ReplaceGlobals(fakeSituationRepository{
		situations: map[int64]situation.Situation{
			1: {ID: 1, IsTemplate: true, Facts: []int64{10}},
		},
		instances: map[int64]situation.TemplateInstance{2: {ID: 2, SituationID: 1}},
	})()

	if _, err := BuildKnowledgeBasePreview(9, 0, time.Now(), lastFactResults(nil), nil); err == nil {
		t.Error("an unknown situation must fail")
	}
	if _, err := BuildKnowledgeBasePreview(1, 9, time.Now(), lastFactResults(nil), nil); err == nil {
		t.Error("an unknown instance must fail")
	}
	failing := func(int64, int64, int64) (HistoryFactsV4, bool, error) {
		return HistoryFactsV4{}, false, errors.New("db")
	}
	if _, err := BuildKnowledgeBasePreview(1, 2, time.Now(), failing, nil); err == nil {
		t.Error("a failing fact read must fail")
	}
}
