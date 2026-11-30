package handler

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/history"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	situation2 "github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/variablesconfig"
)

// fakeSituationRepository serves situations and instances from memory; the methods the tests do not use are not implemented
type fakeSituationRepository struct {
	situation2.Repository
	situations map[int64]situation2.Situation
	instances  map[int64]situation2.TemplateInstance
}

func (r fakeSituationRepository) Get(id int64, _ ...bool) (situation2.Situation, bool, error) {
	s, found := r.situations[id]
	return s, found, nil
}

func (r fakeSituationRepository) GetTemplateInstance(id int64, _ ...bool) (situation2.TemplateInstance, bool, error) {
	si, found := r.instances[id]
	return si, found, nil
}

func TestGetSituationKnowledgeBase(t *testing.T) {
	defer situation2.ReplaceGlobals(fakeSituationRepository{
		situations: map[int64]situation2.Situation{
			1: {ID: 1, IsTemplate: true, Facts: []int64{10}, Parameters: map[string]interface{}{"threshold": 5.0}},
			3: {ID: 3, Parameters: map[string]interface{}{}},
		},
		instances: map[int64]situation2.TemplateInstance{
			2: {ID: 2, SituationID: 1, Parameters: map[string]interface{}{"threshold": 7.0}},
			4: {ID: 4, SituationID: 3},
		},
	})()
	defer variablesconfig.ReplaceGlobals(fakeVariablesConfigRepository{globals: map[string]interface{}{"site": "Lyon"}})()

	previousReader := readLastFactResult
	defer func() { readLastFactResult = previousReader }()
	factTs := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	readLastFactResult = func(situationID int64, instanceID int64, factID int64) (history.HistoryFactsV4, bool, error) {
		if situationID == 1 && instanceID == 2 && factID == 10 {
			return history.HistoryFactsV4{ID: 1, FactID: 10, FactName: "orders", SituationID: 1, SituationInstanceID: 2, Ts: factTs,
				Result: reader.Item{Aggs: map[string]*reader.ItemAgg{"doc_count": {Value: 3.0}}}}, true, nil
		}
		return history.HistoryFactsV4{}, false, nil
	}

	search1 := permissions.New(permissions.TypeSituation, "1", permissions.ActionSearch)
	search3 := permissions.New(permissions.TypeSituation, "3", permissions.ActionSearch)
	listConfig := permissions.New(permissions.TypeConfig, permissions.All, permissions.ActionList)

	serve := func(target string, perms ...permissions.Permission) *httptest.ResponseRecorder {
		req := newRequestWithUser(t, "GET", target, "", perms...)
		rr := httptest.NewRecorder()
		router := chi.NewRouter()
		router.Get("/situations/{id}/knowledge-base", GetSituationKnowledgeBase)
		router.ServeHTTP(rr, req)
		return rr
	}

	t.Run("template instance with global variables", func(t *testing.T) {
		rr := serve("/situations/1/knowledge-base?instanceid=2&time=2026-01-05T08:30:00.000Z", search1, listConfig)
		if rr.Code != http.StatusOK {
			t.Fatalf("wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
		}
		var got history.KnowledgeBasePreview
		decodeSingleJSON(t, rr.Body, &got)

		if got.SituationID != 1 || got.SituationInstanceID != 2 || !got.Ts.Equal(time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)) {
			t.Errorf("unexpected identification: %+v", got)
		}
		if got.KnowledgeBase["threshold"] != 7.0 || got.KnowledgeBase["global_site"] != "Lyon" ||
			got.KnowledgeBase["startofday"] != "2026-01-05T00:00:00.000Z" {
			t.Errorf("unexpected knowledge base: %v", got.KnowledgeBase)
		}
		orders := map[string]interface{}{"aggs": map[string]interface{}{"doc_count": map[string]interface{}{"value": 3.0}}}
		if !reflect.DeepEqual(got.KnowledgeBase["orders"], orders) {
			t.Errorf("unexpected fact: %v", got.KnowledgeBase["orders"])
		}
		if !reflect.DeepEqual(got.GlobalVariables, map[string]interface{}{"global_site": "Lyon"}) {
			t.Errorf("unexpected global variables: %v", got.GlobalVariables)
		}
	})

	t.Run("global variables need the configuration permission", func(t *testing.T) {
		rr := serve("/situations/1/knowledge-base?instanceid=2", search1)
		if rr.Code != http.StatusOK {
			t.Fatalf("wrong status code: got %v want %v", rr.Code, http.StatusOK)
		}
		var got history.KnowledgeBasePreview
		decodeSingleJSON(t, rr.Body, &got)
		if got.GlobalVariables != nil || got.KnowledgeBase["global_site"] != nil {
			t.Errorf("global variables must be left out: %v", got.KnowledgeBase)
		}
	})

	t.Run("situation which is not a template", func(t *testing.T) {
		rr := serve("/situations/3/knowledge-base", search3)
		if rr.Code != http.StatusOK {
			t.Fatalf("wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
		}
	})

	errorCases := []struct {
		name   string
		target string
		perms  []permissions.Permission
		status int
	}{
		{name: "no permission", target: "/situations/1/knowledge-base?instanceid=2", perms: []permissions.Permission{search3}, status: http.StatusForbidden},
		{name: "unknown situation", target: "/situations/9/knowledge-base", perms: []permissions.Permission{permissions.New(permissions.TypeSituation, "9", permissions.ActionSearch)}, status: http.StatusNotFound},
		{name: "template without instance", target: "/situations/1/knowledge-base", perms: []permissions.Permission{search1}, status: http.StatusBadRequest},
		{name: "unknown instance", target: "/situations/1/knowledge-base?instanceid=9", perms: []permissions.Permission{search1}, status: http.StatusNotFound},
		{name: "instance of another situation", target: "/situations/1/knowledge-base?instanceid=4", perms: []permissions.Permission{search1}, status: http.StatusNotFound},
		{name: "instance of a situation which is not a template", target: "/situations/3/knowledge-base?instanceid=4", perms: []permissions.Permission{search3}, status: http.StatusBadRequest},
		{name: "invalid id", target: "/situations/x/knowledge-base", perms: []permissions.Permission{search1}, status: http.StatusBadRequest},
		{name: "invalid time", target: "/situations/1/knowledge-base?instanceid=2&time=yesterday", perms: []permissions.Permission{search1}, status: http.StatusBadRequest},
	}
	for _, tc := range errorCases {
		t.Run(tc.name, func(t *testing.T) {
			rr := serve(tc.target, tc.perms...)
			if rr.Code != tc.status {
				t.Errorf("wrong status code: got %v want %v (%s)", rr.Code, tc.status, rr.Body.String())
			}
		})
	}
}
