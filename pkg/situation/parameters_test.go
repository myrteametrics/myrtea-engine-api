package situation

import (
	"strings"
	"testing"
	"time"
)

// recoverPanic fails the test instead of crashing it when f panics
func recoverPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("panic: %v", recovered)
		}
	}()
	f()
}

func TestEvalParametersKeepsValuesThatAreNotStrings(t *testing.T) {
	parameters := map[string]interface{}{
		"text":    `"delivered"`,
		"number":  12.5,
		"boolean": true,
		"list":    []interface{}{"a"},
		"missing": nil,
	}
	recoverPanic(t, func() { evalParameters(parameters, time.Now()) })

	if parameters["text"] != "delivered" {
		t.Errorf("a string must be evaluated: %v", parameters["text"])
	}
	if parameters["number"] != 12.5 || parameters["boolean"] != true || parameters["missing"] != nil {
		t.Errorf("values that are not strings must be kept as is: %v", parameters)
	}
	if list, ok := parameters["list"].([]interface{}); !ok || len(list) != 1 || list[0] != "a" {
		t.Errorf("values that are not strings must be kept as is: %v", parameters["list"])
	}
}

func TestIsValidRejectsParametersThatAreNotStrings(t *testing.T) {
	const expected = "parameters: the value of the key number could not be evaluated: it must be a string holding an expression, got float64"

	situation := Situation{Name: "s", Facts: []int64{1}, Parameters: map[string]interface{}{"number": 12.5}}
	instance := TemplateInstance{Name: "i", Parameters: map[string]interface{}{"number": 12.5}}

	recoverPanic(t, func() {
		if ok, err := situation.IsValid(); ok || err == nil || err.Error() != expected {
			t.Errorf("situation: got %v, %v", ok, err)
		}
	})
	recoverPanic(t, func() {
		if ok, err := instance.IsValid(); ok || err == nil || err.Error() != expected {
			t.Errorf("instance: got %v, %v", ok, err)
		}
	})
}

func TestIsValidParameters(t *testing.T) {
	valid := map[string]interface{}{"text": `"delivered"`, "number": "12.5", "date": "startOf(now, \"day\")"}
	if ok, err := (Situation{Name: "s", Facts: []int64{1}, Parameters: valid}).IsValid(); !ok {
		t.Errorf("valid situation parameters refused: %v", err)
	}
	if ok, err := (TemplateInstance{Name: "i", Parameters: valid}).IsValid(); !ok {
		t.Errorf("valid instance parameters refused: %v", err)
	}

	_, err := (TemplateInstance{Name: "i", Parameters: map[string]interface{}{"word": "delivered"}}).IsValid()
	if err == nil || !strings.HasPrefix(err.Error(), "parameters: the value of the key word could not be evaluated: ") {
		t.Errorf("an unknown variable must be refused with the usual message: %v", err)
	}
}
