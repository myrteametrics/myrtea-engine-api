package httputil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lib/pq"
)

func TestJSON(t *testing.T) {
	req, err := http.NewRequest("GET", "/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		JSON(w, r, map[string]interface{}{"val1": 3, "val2": "test", "val3": map[string]interface{}{"val4": 8}, "val5": []string{"a", "b"}})
	}).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v", status, http.StatusOK)
	}

	expected := `{"val1":3,"val2":"test","val3":{"val4":8},"val5":["a","b"]}` + "\n"
	if rr.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v", rr.Body.String(), expected)
	}
}

func TestJSONMap(t *testing.T) {
	req, err := http.NewRequest("GET", "/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		JSON(w, r, map[string]interface{}{
			"test1": map[string]interface{}{"val1": 3, "val2": "test", "val3": map[string]interface{}{"val4": 8}, "val5": []string{"a", "b"}},
			"test2": map[string]interface{}{"val1": 3, "val2": "test", "val3": map[string]interface{}{"val4": 8}, "val5": []string{"a", "b"}},
		})
	}).ServeHTTP(rr, req)

	if status := rr.Code; status != http.StatusOK {
		t.Errorf("handler returned wrong status code: got %v want %v", status, http.StatusOK)
	}

	expected := `{"test1":{"val1":3,"val2":"test","val3":{"val4":8},"val5":["a","b"]},"test2":{"val1":3,"val2":"test","val3":{"val4":8},"val5":["a","b"]}}` + "\n"
	if rr.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v", rr.Body.String(), expected)
	}
}

func TestErrorDatabaseViolations(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		status  int
		details string
	}{
		{"name", fmt.Errorf("couldn't query the database:%w", &pq.Error{Code: "23505", Constraint: "model_v1_name_key", Detail: "Key (name)=(my model) already exists."}),
			http.StatusBadRequest, `a model named "my model" already exists`},
		{"composite", &pq.Error{Code: "23505", Constraint: "unq_situation_template_instances_v1_situationid_name", Detail: "Key (situation_id, name)=(12, a, b) already exists."},
			http.StatusBadRequest, `a template instance named "a, b" already exists in this situation`},
		{"login", &pq.Error{Code: "23505", Constraint: "users_v4_login_key", Detail: "Key (login)=(jdoe) already exists."},
			http.StatusBadRequest, `a user with the login "jdoe" already exists`},
		{"localized detail", &pq.Error{Code: "23505", Constraint: "roles_v4_name_key", Detail: "La clé « (name)=(admin) » existe déjà."},
			http.StatusBadRequest, `a role with this name already exists`},
		{"unknown constraint", &pq.Error{Code: "23505", Constraint: "other", Detail: "Key (a)=(b) already exists."},
			http.StatusBadRequest, `a resource with the same values already exists: Key (a)=(b) already exists.`},
		{"too long", &pq.Error{Code: "22001", Message: "value too long for type character varying(100)"},
			http.StatusBadRequest, `a value is too long, it must not exceed 100 characters`},
		{"other error", &pq.Error{Code: "23503"}, http.StatusInternalServerError, ``},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/test", nil)
			rr := httptest.NewRecorder()
			Error(rr, req, ErrAPIDBInsertFailed, tt.err)

			var apiError APIError
			if err := json.NewDecoder(rr.Body).Decode(&apiError); err != nil {
				t.Fatal(err)
			}
			if rr.Code != tt.status || apiError.Status != tt.status {
				t.Errorf("unexpected status: got %d (body %d) want %d", rr.Code, apiError.Status, tt.status)
			}
			if apiError.Details != tt.details {
				t.Errorf("unexpected details: got %q want %q", apiError.Details, tt.details)
			}
		})
	}
}
