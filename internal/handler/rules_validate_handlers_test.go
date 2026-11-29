package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/rule"
)

// A rule whose expressions hold a newline, a tab or a backslash validates, and marshals as the repository does to store it.
// It needs ruleeng.Expression.MarshalJSON to escape them (myrtea-sdk, fixed after v5.4.7).
func TestValidateRuleWithMultilineExpressions(t *testing.T) {
	body := `{"name": "rule", "description": "multiline", "enabled": true, "cases": [{
		"name": "case",
		"condition": "a > 1\n\t&& b =~ \"\\\\d+\"",
		"enabled": true,
		"actions": [{
			"name": "\"set\"",
			"enabled": true,
			"parameters": {"path": "\"C:\\\\temp\"", "label": "\"line 1\\nline 2\""}
		}]
	}]}`
	condition := "a > 1\n\t&& b =~ \"\\\\d+\""

	req := newRequestWithUser(t, "POST", "/engine/rules/validate", body)
	rr := httptest.NewRecorder()
	http.HandlerFunc(ValidateRule).ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("wrong status code: got %v want %v (%s)", rr.Code, http.StatusOK, rr.Body.String())
	}
	var validated rule.Rule
	decodeSingleJSON(t, rr.Body, &validated)
	if len(validated.Cases) != 1 || len(validated.Cases[0].Actions) != 1 {
		t.Fatalf("unexpected validated rule: %+v", validated)
	}
	if string(validated.Cases[0].Condition) != condition {
		t.Errorf("the condition changed: %q", validated.Cases[0].Condition)
	}

	// The repository stores the rule with json.Marshal
	stored, err := json.Marshal(validated)
	if err != nil {
		t.Fatalf("the rule cannot be marshalled: %v", err)
	}
	var reloaded rule.Rule
	if err := json.Unmarshal(stored, &reloaded); err != nil {
		t.Fatal(err)
	}
	if string(reloaded.Cases[0].Condition) != condition ||
		string(reloaded.Cases[0].Actions[0].Parameters["path"]) != `"C:\\temp"` ||
		string(reloaded.Cases[0].Actions[0].Parameters["label"]) != `"line 1\nline 2"` {
		t.Errorf("the rule changed through its storage: %+v", reloaded.Cases[0])
	}
	if ok, err := reloaded.IsValid(); !ok {
		t.Errorf("the reloaded rule is not valid: %v", err)
	}
}
