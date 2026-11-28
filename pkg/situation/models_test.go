package situation

import (
	"strings"
	"testing"
)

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
