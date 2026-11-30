package roles

import (
	"strings"
	"testing"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
)

func TestRoleIsValidName(t *testing.T) {
	cases := []struct {
		name    string
		role    Role
		wantErr bool
	}{
		{"valid name", Role{Name: "admin"}, false},
		{"missing name", Role{}, true},
		{"name made only of spaces", Role{Name: " \t "}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ok, err := c.role.IsValid()
			if ok == c.wantErr || (err != nil) != c.wantErr {
				t.Errorf("IsValid() = %v, %v; want error %v", ok, err, c.wantErr)
			}
		})
	}
}

func TestRoleIsValidKeys(t *testing.T) {
	homePage := strings.Repeat("a", HomePageMaxLength+1)
	cases := []struct {
		name  string
		role  Role
		key   string
		field string
	}{
		{"missing name", Role{}, apierrors.KeyValidationMissingField, "Name"},
		{"name too long", Role{Name: strings.Repeat("a", NameMaxLength+1)}, apierrors.KeyValidationTooLong, "name"},
		{"home page too long", Role{Name: "admin", HomePage: &homePage}, apierrors.KeyValidationTooLong, "homePage"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.role.IsValid()
			keyed, ok := apierrors.From(err)
			if !ok {
				t.Fatalf("IsValid() error %v has no key", err)
			}
			if keyed.Key != c.key || keyed.Params["field"] != c.field {
				t.Errorf("IsValid() key = %q, params %v; want %q with field %q", keyed.Key, keyed.Params, c.key, c.field)
			}
		})
	}
}

func TestRoleNormalizeTrimsName(t *testing.T) {
	role := Role{Name: "  operators  "}
	role.Normalize()
	if role.Name != "operators" {
		t.Errorf("Normalize() name = %q, want %q", role.Name, "operators")
	}
}