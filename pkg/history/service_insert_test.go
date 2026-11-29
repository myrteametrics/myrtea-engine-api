package history

import (
	"reflect"
	"testing"
	"time"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-sdk/v5/expression"
)

// legacyExtractFactData is extractFactData as it was: a fact without stored result put an empty map under the key ""
func legacyExtractFactData(situationID int64, instanceID int64, historyFactsNew []HistoryFactsV4, existingFactIDs []int64, readLastFact LastFactResultReader) ([]HistoryFactsV4, map[string]interface{}) {
	data := make(map[string]interface{})
	all := make([]HistoryFactsV4, 0)
	for _, f := range historyFactsNew {
		m, _ := f.Result.ToAbstractMap()
		data[f.FactName] = m
		all = append(all, f)
	}
	for _, factID := range existingFactIDs {
		exists := false
		for _, f := range historyFactsNew {
			if factID == f.FactID {
				exists = true
			}
		}
		if !exists {
			last, _, _ := readLastFact(situationID, instanceID, factID)
			m, _ := last.Result.ToAbstractMap()
			data[last.FactName] = m
			all = append(all, last)
		}
	}
	return all, data
}

func TestExtractFactDataWithoutStoredResult(t *testing.T) {
	ts := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	newResult := HistoryFactsV4{ID: 7, FactID: 1, FactName: "fresh", SituationID: 1, SituationInstanceID: 2, Ts: ts,
		Result: reader.Item{Aggs: map[string]*reader.ItemAgg{"doc_count": {Value: 4.0}}}}
	readLastFact := lastFactResults(map[int64]HistoryFactsV4{
		2: {ID: 8, FactID: 2, FactName: "stored", SituationID: 1, SituationInstanceID: 2, Ts: ts,
			Result: reader.Item{Aggs: map[string]*reader.ItemAgg{"doc_count": {Value: 5.0}}}},
	})
	// Fact 3 has no stored result
	facts, data, err := extractFactData(1, 2, []HistoryFactsV4{newResult}, []int64{1, 2, 3}, readLastFact)
	if err != nil {
		t.Fatal(err)
	}
	legacyFacts, legacyData := legacyExtractFactData(1, 2, []HistoryFactsV4{newResult}, []int64{1, 2, 3}, readLastFact)

	if _, found := data[""]; found {
		t.Errorf("a fact without stored result must be absent: %v", data)
	}
	if _, found := legacyData[""]; !found {
		t.Fatalf("the legacy reference does not reproduce the former behaviour: %v", legacyData)
	}

	// The only difference is the "" key
	delete(legacyData, "")
	if !reflect.DeepEqual(data, legacyData) {
		t.Errorf("flattened data changed:\n got %v\nwas %v", data, legacyData)
	}
	// The fact list, which the history insert uses, is unchanged (zero value for the fact without result included)
	if !reflect.DeepEqual(facts, legacyFacts) || len(facts) != 3 || facts[2].ID != 0 {
		t.Errorf("fact list changed:\n got %+v\nwas %+v", facts, legacyFacts)
	}
}

// Expressions (expression facts and rule conditions alike, both evaluated by expression.Process) cannot read
// an empty top-level key: a root name must be an identifier, which cannot be empty. Removing the "" key changes
// no expression result.
func TestEmptyKeyIsNotReadByExpressions(t *testing.T) {
	withEmptyKey := func() map[string]interface{} {
		return map[string]interface{}{"": map[string]interface{}{}, "stored": map[string]interface{}{"aggs": map[string]interface{}{"doc_count": map[string]interface{}{"value": 5.0}}}}
	}
	withoutEmptyKey := func() map[string]interface{} {
		data := withEmptyKey()
		delete(data, "")
		return data
	}

	expressions := []string{
		`stored.aggs.doc_count.value > 1`,
		`length([""])`,
		`"" == ""`,
		`[""]`,
		`{"": 1}`,
		`stored[""] ?? "none"`,
		`missing ?? "none"`,
	}
	for _, expr := range expressions {
		got, err := expression.Process(expression.LangEval, expr, withoutEmptyKey())
		was, wasErr := expression.Process(expression.LangEval, expr, withEmptyKey())
		if !reflect.DeepEqual(got, was) || (err == nil) != (wasErr == nil) {
			t.Errorf("%s: %v (%v), was %v (%v)", expr, got, err, was, wasErr)
		}
	}

	expressionFacts := []situation.ExpressionFact{{Name: "ratio", Expression: "stored.aggs.doc_count.value / 2"}}
	if got, was := EvaluateExpressionFacts(expressionFacts, withoutEmptyKey()), EvaluateExpressionFacts(expressionFacts, withEmptyKey()); !reflect.DeepEqual(got, was) {
		t.Errorf("expression facts changed: %v, was %v", got, was)
	}
}
