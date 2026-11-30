package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/evaluator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/model"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-sdk/v5/engine"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/variablesconfig"
)

// fakeVariablesConfigRepository serves global variables from memory; the methods the tests do not use are not implemented
type fakeVariablesConfigRepository struct {
	variablesconfig.Repository
	globals map[string]interface{}
}

func (r fakeVariablesConfigRepository) GetAllAsMap() (map[string]interface{}, error) {
	return r.globals, nil
}

func TestScanFactESQueryVariablesGlobalVariables(t *testing.T) {
	defer variablesconfig.ReplaceGlobals(fakeVariablesConfigRepository{globals: map[string]interface{}{"threshold": "10"}})()

	request := model.FactESQueryReq{
		Params: model.Params{FactParams: map[string]interface{}{"given": `"x"`}},
		Fact: engine.Fact{
			Name:   "fact",
			Model:  "model",
			Intent: &engine.IntentFragment{Operator: engine.Count, Term: "model"},
			Condition: &engine.BooleanFragment{
				Operator: engine.And,
				Fragments: []engine.ConditionFragment{
					&engine.LeafConditionFragment{Operator: engine.For, Field: "a", Value: "global_threshold"},
					&engine.LeafConditionFragment{Operator: engine.For, Field: "b", Value: "threshold"},
					&engine.LeafConditionFragment{Operator: engine.From, Field: "c", Value: "startofday"},
					&engine.LeafConditionFragment{Operator: engine.For, Field: "d", Value: "given"},
					&engine.LeafConditionFragment{Operator: engine.For, Field: "e", Value: "missing"},
				},
			},
		},
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}

	req := newRequestWithUser(t, "POST", "/engine/facts/es/variables", string(body),
		permissions.New(permissions.TypeFact, permissions.All, permissions.ActionGet))
	rr := httptest.NewRecorder()
	http.HandlerFunc(ScanFactESQueryVariables).ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
	}
	var got []evaluator.FactVariable
	decodeSingleJSON(t, rr.Body, &got)

	// A global variable is read as global_<key>, as at evaluation: its bare key is not available
	expected := []evaluator.FactVariable{{Name: "missing"}, {Name: "threshold"}}
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("got %+v, want %+v", got, expected)
	}
}
