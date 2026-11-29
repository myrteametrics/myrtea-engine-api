package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/evaluator"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/users"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/variablesconfig"
)

// newRequestWithUser builds a request carrying a security context with the given permissions
func newRequestWithUser(t *testing.T, method string, target string, body string, perms ...permissions.Permission) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	user := users.UserWithPermissions{Permissions: perms}
	return req.WithContext(context.WithValue(req.Context(), httputil.ContextKeyUser, user))
}

// decodeSingleJSON decodes the body and fails when it holds anything else than one JSON document
func decodeSingleJSON(t *testing.T, body *bytes.Buffer, target interface{}) {
	t.Helper()
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(target); err != nil {
		t.Fatalf("invalid JSON body: %v", err)
	}
	if decoder.More() {
		t.Fatalf("the body holds more than one JSON document")
	}
}

func TestValidateExpressionSyntax(t *testing.T) {
	testCases := []struct {
		name     string
		body     string
		expected evaluator.SyntaxValidationResult
	}{
		{
			name:     "valid",
			body:     `{"expression": "a.b > 10 && now != \"\""}`,
			expected: evaluator.SyntaxValidationResult{Valid: true, Errors: []evaluator.SyntaxError{}},
		},
		{
			name: "invalid, unknown fields ignored",
			body: `{"expression": "a.b > 10 &&", "variables": {"a": 1}, "other": true}`,
			expected: evaluator.SyntaxValidationResult{Valid: false, Errors: []evaluator.SyntaxError{
				{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 12, EndLine: 1, EndColumn: 12},
			}},
		},
		{
			name: "empty",
			body: `{"expression": ""}`,
			expected: evaluator.SyntaxValidationResult{Valid: false, Errors: []evaluator.SyntaxError{
				{Message: "unexpected EOF while scanning extensions", Line: 1, Column: 1, EndLine: 1, EndColumn: 1},
			}},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// No permission: any authenticated user can check a syntax
			req := newRequestWithUser(t, "POST", "/engine/expression/validate", tc.body)
			rr := httptest.NewRecorder()
			http.HandlerFunc(ValidateExpressionSyntax).ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
			}
			var got evaluator.SyntaxValidationResult
			decodeSingleJSON(t, rr.Body, &got)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Errorf("got %+v, want %+v", got, tc.expected)
			}
		})
	}
}

func TestEvaluateExpression(t *testing.T) {
	templateGet := permissions.New(permissions.TypeTemplate, permissions.All, permissions.ActionGet)

	req := newRequestWithUser(t, "POST", "/engine/expression/evaluate", `{"expression": "a + 1", "variables": {"a": 2}}`, templateGet)
	rr := httptest.NewRecorder()
	http.HandlerFunc(EvaluateExpression).ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
	}
	var response map[string]interface{}
	decodeSingleJSON(t, rr.Body, &response)
	if response["body"] != float64(3) {
		t.Errorf("unexpected body: %v", response)
	}

	req = newRequestWithUser(t, "POST", "/engine/expression/evaluate", `{"expression": "a + 1"}`)
	rr = httptest.NewRecorder()
	http.HandlerFunc(EvaluateExpression).ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Errorf("wrong status code without permission: got %v want %v", rr.Code, http.StatusForbidden)
	}
}

func TestEvaluateExpressionErrorsAreASingleDocument(t *testing.T) {
	templateGet := permissions.New(permissions.TypeTemplate, permissions.All, permissions.ActionGet)

	testCases := []struct {
		name string
		body string
		code int
	}{
		{name: "not JSON", body: `{"expression": `, code: httputil.ErrAPIDecodeJSONBody.Code},
		{name: "missing expression", body: `{"variables": {}}`, code: httputil.ErrAPIMissingParam.Code},
		{name: "expression not text", body: `{"expression": 1}`, code: httputil.ErrAPIResourceInvalid.Code},
		{name: "variables not an object", body: `{"expression": "1", "variables": []}`, code: httputil.ErrAPIResourceInvalid.Code},
		{name: "parse error", body: `{"expression": "a >"}`, code: httputil.ErrAPIResourceInvalid.Code},
		{name: "evaluation error", body: `{"expression": "a > 1"}`, code: httputil.ErrAPIResourceInvalid.Code},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := newRequestWithUser(t, "POST", "/engine/expression/evaluate", tc.body, templateGet)
			rr := httptest.NewRecorder()
			http.HandlerFunc(EvaluateExpression).ServeHTTP(rr, req)

			if rr.Code != http.StatusBadRequest {
				t.Fatalf("wrong status code: got %v want %v", rr.Code, http.StatusBadRequest)
			}
			var apiError httputil.APIError
			decodeSingleJSON(t, rr.Body, &apiError)
			if apiError.Status != http.StatusBadRequest || apiError.Code != tc.code {
				t.Errorf("unexpected error: %+v", apiError)
			}
			if tc.code == httputil.ErrAPIResourceInvalid.Code && apiError.Details == "" {
				t.Errorf("the details of a resource error must be returned: %+v", apiError)
			}
		})
	}
}

func TestValidateExpressionSyntaxBadRequest(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":            `{"expression": `,
		"missing expression":  `{"variables": {}}`,
		"expression not text": `{"expression": 12}`,
	} {
		t.Run(name, func(t *testing.T) {
			req := newRequestWithUser(t, "POST", "/engine/expression/validate", body)
			rr := httptest.NewRecorder()
			http.HandlerFunc(ValidateExpressionSyntax).ServeHTTP(rr, req)

			if rr.Code != http.StatusBadRequest {
				t.Fatalf("wrong status code: got %v want %v", rr.Code, http.StatusBadRequest)
			}
			var apiError httputil.APIError
			decodeSingleJSON(t, rr.Body, &apiError)
		})
	}
}

func TestGetExpressionLanguage(t *testing.T) {
	// No permission: any authenticated user can read the language description
	req := newRequestWithUser(t, "GET", "/engine/expression/language", "")
	rr := httptest.NewRecorder()
	http.HandlerFunc(GetExpressionLanguage).ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("wrong status code: got %v want %v", rr.Code, http.StatusOK)
	}
	var got evaluator.LanguageDescription
	decodeSingleJSON(t, rr.Body, &got)
	if !reflect.DeepEqual(got, evaluator.Language()) {
		t.Errorf("the response is not the language description")
	}
	if got.GlobalVariablePrefix != "global_" || len(got.Functions) == 0 {
		t.Errorf("unexpected description: %+v", got)
	}
}

func TestScanExpressionRuntimeVariables(t *testing.T) {
	defer variablesconfig.ReplaceGlobals(fakeVariablesConfigRepository{globals: map[string]interface{}{"site": "Lyon"}})()
	templateGet := permissions.New(permissions.TypeTemplate, permissions.All, permissions.ActionGet)

	testCases := []struct {
		name      string
		body      string
		expected  string
		variables []string
	}{
		{
			name:      "global variable",
			body:      `{"expression": "\"Site \" + global_site"}`,
			expected:  "Site Lyon",
			variables: []string{"global_site"},
		},
		{
			name:      "date keyword is a date",
			body:      `{"expression": "format_date(startofday, \"15:04\")"}`,
			expected:  "00:00",
			variables: []string{"startofday"},
		},
		{
			name:      "given variables take precedence",
			body:      `{"expression": "now + \" \" + global_site", "variables": {"now": "today", "global_site": "Paris"}}`,
			expected:  "today Paris",
			variables: []string{"now", "global_site"},
		},
		{
			name:      "unknown variables keep their placeholder",
			body:      `{"expression": "\"Hello \" + name"}`,
			expected:  "Hello {{ name }}",
			variables: []string{"name"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			req := newRequestWithUser(t, "POST", "/engine/expression/scan", tc.body, templateGet)
			rr := httptest.NewRecorder()
			http.HandlerFunc(ScanExpression).ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("wrong status code: got %v want %v", rr.Code, http.StatusOK)
			}
			var got struct {
				Body      string   `json:"body"`
				Variables []string `json:"variables"`
				OK        bool     `json:"ok"`
			}
			decodeSingleJSON(t, rr.Body, &got)
			if !got.OK || got.Body != tc.expected || !reflect.DeepEqual(got.Variables, tc.variables) {
				t.Errorf("got %+v, want body %q and variables %v", got, tc.expected, tc.variables)
			}
		})
	}
}

func TestScanExpressionMalformedRequest(t *testing.T) {
	templateGet := permissions.New(permissions.TypeTemplate, permissions.All, permissions.ActionGet)
	req := newRequestWithUser(t, "POST", "/engine/expression/scan", `{"expression": `, templateGet)
	rr := httptest.NewRecorder()
	http.HandlerFunc(ScanExpression).ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("wrong status code: got %v want %v", rr.Code, http.StatusBadRequest)
	}
	var apiError httputil.APIError
	decodeSingleJSON(t, rr.Body, &apiError)
	if apiError.Code != httputil.ErrAPIDecodeJSONBody.Code {
		t.Errorf("unexpected error %+v", apiError)
	}
}
