package roles

import "testing"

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

func TestRoleNormalizeTrimsName(t *testing.T) {
	role := Role{Name: "  operators  "}
	role.Normalize()
	if role.Name != "operators" {
		t.Errorf("Normalize() name = %q, want %q", role.Name, "operators")
	}
}