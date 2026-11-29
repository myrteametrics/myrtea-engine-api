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
