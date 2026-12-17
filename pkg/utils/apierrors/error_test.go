package apierrors

import (
	"errors"
	"fmt"
	"testing"
)

func TestHelpers(t *testing.T) {
	tests := []struct {
		name    string
		err     *Error
		key     string
		message string
	}{
		{"missing", Missing("Name"), KeyValidationMissingField, "missing Name"},
		{"too long", TooLong("name", 100), KeyValidationTooLong, "name must not exceed 100 characters"},
		{"too short", TooShort("login", 3), KeyValidationTooShort, "login is too short (less than 3 characters)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err.Key != tt.key {
				t.Errorf("unexpected key: got %q want %q", tt.err.Key, tt.key)
			}
			if tt.err.Error() != tt.message {
				t.Errorf("unexpected message: got %q want %q", tt.err.Error(), tt.message)
			}
		})
	}
}

func TestErrorfWrapsTheCause(t *testing.T) {
	cause := errors.New("bad expression")
	err := Errorf(KeyScheduleInvalidCron, Params{"expression": "x"}, "invalid CronExpr: %w", cause)
	if err.Error() != "invalid CronExpr: bad expression" {
		t.Errorf("unexpected message: %q", err.Error())
	}
	if !errors.Is(err, cause) {
		t.Error("the cause is not reachable from the keyed error")
	}
}

func TestFrom(t *testing.T) {
	keyed := Missing("Facts")
	if found, ok := From(fmt.Errorf("situation is invalid: %w", keyed)); !ok || found != keyed {
		t.Errorf("the wrapped keyed error is not found: %v %v", found, ok)
	}
	if _, ok := From(errors.New("plain")); ok {
		t.Error("a keyed error is found in a plain error")
	}
	if _, ok := From(nil); ok {
		t.Error("a keyed error is found in a nil error")
	}
}
