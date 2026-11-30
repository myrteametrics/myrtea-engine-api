package httputil

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lib/pq"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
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
		key     string
		params  string
	}{
		{"name", fmt.Errorf("couldn't query the database:%w", &pq.Error{Code: "23505", Constraint: "model_v1_name_key", Detail: "Key (name)=(my model) already exists."}),
			http.StatusBadRequest, `a model named "my model" already exists`,
			apierrors.KeyResourceDuplicateName, `{"name":"my model","resource":"model"}`},
		{"composite", &pq.Error{Code: "23505", Constraint: "unq_situation_template_instances_v1_situationid_name", Detail: "Key (situation_id, name)=(12, a, b) already exists."},
			http.StatusBadRequest, `a template instance named "a, b" already exists in this situation`,
			apierrors.KeyResourceDuplicateName, `{"name":"a, b","resource":"template_instance"}`},
		{"login", &pq.Error{Code: "23505", Constraint: "users_v4_login_key", Detail: "Key (login)=(jdoe) already exists."},
			http.StatusBadRequest, `a user with the login "jdoe" already exists`,
			apierrors.KeyResourceDuplicateValue, `{"field":"login","resource":"user","value":"jdoe"}`},
		{"localized detail", &pq.Error{Code: "23505", Constraint: "roles_v4_name_key", Detail: "La clé « (name)=(admin) » existe déjà."},
			http.StatusBadRequest, `a role with this name already exists`,
			apierrors.KeyResourceDuplicate, `{"field":"name","resource":"role"}`},
		{"fixed message", &pq.Error{Code: "23505", Constraint: "unique_default_true", Detail: `Key ("default")=(t) already exists.`},
			http.StatusBadRequest, `another elasticsearch configuration is already the default one`,
			apierrors.KeyElasticConfigDefaultExists, `null`},
		{"unknown constraint", &pq.Error{Code: "23505", Constraint: "other", Detail: "Key (a)=(b) already exists."},
			http.StatusBadRequest, `a resource with the same values already exists: Key (a)=(b) already exists.`,
			apierrors.KeyResourceDuplicateUnknown, `null`},
		{"too long", &pq.Error{Code: "22001", Message: "value too long for type character varying(100)"},
			http.StatusBadRequest, `a value is too long, it must not exceed 100 characters`,
			apierrors.KeyValidationValueTooLong, `{"max":100}`},
		{"too long without limit", &pq.Error{Code: "22001", Message: "value too long"},
			http.StatusBadRequest, `a value is too long`,
			apierrors.KeyValidationValueTooLongNoLimit, `null`},
		{"other error", &pq.Error{Code: "23503"}, http.StatusInternalServerError, ``, ``, `null`},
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
			checkKey(t, apiError, tt.key, tt.params)
		})
	}
}

func TestErrorKeys(t *testing.T) {
	tests := []struct {
		name     string
		apiError APIError
		err      error
		details  string
		key      string
		params   string
	}{
		{"keyed error", ErrAPIResourceInvalid,
			apierrors.New(apierrors.KeyModelInUseByFacts, apierrors.Params{"count": 2, "facts": []string{"a", "b"}}, "model is used by 2 fact(s)"),
			"model is used by 2 fact(s)", apierrors.KeyModelInUseByFacts, `{"count":2,"facts":["a","b"]}`},
		{"wrapped keyed error", ErrAPIResourceInvalid, fmt.Errorf("job is invalid:%w", apierrors.Missing("FactIds")),
			"job is invalid:missing FactIds", apierrors.KeyValidationMissingField, `{"field":"FactIds"}`},
		{"keyed error with hidden details", ErrAPIProcessError,
			apierrors.Errorf(apierrors.KeyFolderMaxDepth, apierrors.Params{"max": 5}, "maximum folder depth of %d has been reached", 5),
			"", apierrors.KeyFolderMaxDepth, `{"max":5}`},
		{"default key", ErrAPIDecodeJSONBody, errors.New("unexpected EOF"),
			"", apierrors.KeyRequestInvalidJSON, `null`},
		{"default key without error", ErrAPISecurityNoPermissions, nil,
			"", apierrors.KeySecurityForbidden, `null`},
		{"missing field of the SDK", ErrAPIResourceInvalid, errors.New("Missing Model"),
			"Missing Model", apierrors.KeyValidationMissingField, `{"field":"Model"}`},
		{"plain error", ErrAPIResourceInvalid, errors.New("invalid field"),
			"invalid field", "", `null`},
		{"missing parameter out of a validation", ErrAPIMissingParam, errors.New("missing id"),
			"", "", `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/test", nil)
			rr := httptest.NewRecorder()
			Error(rr, req, tt.apiError, tt.err)

			var apiError APIError
			if err := json.NewDecoder(rr.Body).Decode(&apiError); err != nil {
				t.Fatal(err)
			}
			if apiError.Details != tt.details {
				t.Errorf("unexpected details: got %q want %q", apiError.Details, tt.details)
			}
			checkKey(t, apiError, tt.key, tt.params)
		})
	}
}

// checkKey checks the key of an API error and its parameters, given as JSON
func checkKey(t *testing.T, apiError APIError, key string, params string) {
	t.Helper()
	if apiError.Key != key {
		t.Errorf("unexpected key: got %q want %q", apiError.Key, key)
	}
	gotParams, err := json.Marshal(apiError.Params)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotParams) != params {
		t.Errorf("unexpected params: got %s want %s", gotParams, params)
	}
}
