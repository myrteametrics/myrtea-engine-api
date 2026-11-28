package situation

import (
	"strings"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
)

func TestSituationIsValidKeys(t *testing.T) {
	cases := []struct {
		name      string
		situation Situation
		key       string
		params    apierrors.Params
	}{
		{"missing facts", Situation{Name: "s"}, apierrors.KeyValidationMissingField, apierrors.Params{"field": "Facts"}},
		{"parameter not evaluable", Situation{Name: "s", Facts: []int64{1}, Parameters: map[string]interface{}{"status": "delivered"}},
			apierrors.KeyValidationExpressionNotEvaluable, apierrors.Params{"key": "status"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.situation.IsValid()
			keyed, ok := apierrors.From(err)
			if !ok {
				t.Fatalf("IsValid() error %v has no key", err)
			}
			if keyed.Key != c.key || len(keyed.Params) != len(c.params) {
				t.Fatalf("IsValid() key = %q, params %v; want %q, params %v", keyed.Key, keyed.Params, c.key, c.params)
			}
			for name, value := range c.params {
				if keyed.Params[name] != value {
					t.Errorf("IsValid() param %s = %v, want %v", name, keyed.Params[name], value)
				}
			}
		})
	}
}

func TestSituationIsValidNameLength(t *testing.T) {
	s := Situation{Name: strings.Repeat("é", NameMaxLength), Facts: []int64{1}}
	if ok, err := s.IsValid(); !ok {
		t.Errorf("Expected a name of %d characters to be valid, got %v", NameMaxLength, err)
	}

	s.Name = strings.Repeat("é", NameMaxLength+1)
	if ok, err := s.IsValid(); ok || err == nil || err.Error() != "name must not exceed 100 characters" {
		t.Errorf("Expected a name of %d characters to be invalid, got %v", NameMaxLength+1, err)
	}
}

func TestTemplateInstanceIsValidNameLength(t *testing.T) {
	i := TemplateInstance{Name: strings.Repeat("a", NameMaxLength)}
	if ok, err := i.IsValid(); !ok {
		t.Errorf("Expected a name of %d characters to be valid, got %v", NameMaxLength, err)
	}

	i.Name = strings.Repeat("a", NameMaxLength+1)
	if ok, err := i.IsValid(); ok || err == nil || err.Error() != "name must not exceed 100 characters" {
		t.Errorf("Expected a name of %d characters to be invalid, got %v", NameMaxLength+1, err)
	}
}
