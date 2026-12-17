// Package apierrors gives the business errors returned by the API a stable key and parameters,
// so that a client can translate them instead of displaying their English message.
//
// A keyed error is an ordinary error: its Error() is the English sentence returned in the "details" field
// of the API error, and httputil.Error copies its key and parameters to the "key" and "params" fields.
// The keys are listed in keys.go and must stay stable once published.
package apierrors

import (
	"errors"
	"fmt"
)

// Params are the values a client inserts in the translation of a key.
// Values are strings, numbers or lists of strings.
type Params map[string]any

// Error is an error explained by a stable key and its parameters
type Error struct {
	Key     string
	Params  Params
	message string
	err     error
}

// New returns an error with a key, its parameters and its English message
func New(key string, params Params, message string) *Error {
	return &Error{Key: key, Params: params, message: message}
}

// Errorf returns an error with a key, its parameters and an English message formatted with fmt.Errorf
// (so a %w verb keeps the wrapped error reachable with errors.Is and errors.As)
func Errorf(key string, params Params, format string, args ...any) *Error {
	err := fmt.Errorf(format, args...)
	return &Error{Key: key, Params: params, message: err.Error(), err: errors.Unwrap(err)}
}

// Error returns the English message of the error
func (e *Error) Error() string {
	return e.message
}

// Unwrap returns the error wrapped by Errorf, if any
func (e *Error) Unwrap() error {
	return e.err
}

// Missing returns the error of a missing mandatory field, ie. "missing Name"
func Missing(field string) *Error {
	return New(KeyValidationMissingField, Params{"field": field}, "missing "+field)
}

// TooLong returns the error of a field longer than its maximum number of characters,
// ie. "name must not exceed 100 characters"
func TooLong(field string, max int) *Error {
	return Errorf(KeyValidationTooLong, Params{"field": field, "max": max}, "%s must not exceed %d characters", field, max)
}

// TooShort returns the error of a field shorter than its minimum number of characters,
// ie. "login is too short (less than 3 characters)"
func TooShort(field string, min int) *Error {
	return Errorf(KeyValidationTooShort, Params{"field": field, "min": min}, "%s is too short (less than %d characters)", field, min)
}

// From returns the keyed error found in the chain of err, if any
func From(err error) (*Error, bool) {
	return errors.AsType[*Error](err)
}
