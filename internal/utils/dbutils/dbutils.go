package dbutils

import (
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"go.uber.org/zap"
)

var ErrNoRowDeleted = errors.New("no row deleted (or multiple row deleted) instead of 1 row")

// DBQueryOptionnal regroups all parameters used to alter an SQL Query with externals parameters
type DBQueryOptionnal struct {
	Limit  int
	Offset int
	MaxAge time.Duration
	// Sorts []string // TODO : real sorting struct (order by)
	// Filters []string // TODO : real filters struct (where)
}

// UniqueViolation checks if the error is of code 23505
func UniqueViolation(err error) *pq.Error {
	if pqerr, ok := errors.AsType[*pq.Error](err); ok && pqerr.Code == "23505" {
		return pqerr
	}
	return nil
}

// uniqueConstraint describes the resource protected by a unique constraint, to explain a violation of this constraint
type uniqueConstraint struct {
	resource string // resource with its article, ie. "a model"
	field    string // field which must be unique, ie. "name"
	// trimStart and trimEnd are the number of key values before and after the field value in the violation detail
	// (for composite constraints, ie. (situation_id, name) has trimStart = 1)
	trimStart int
	trimEnd   int
	scope     string // scope of the uniqueness for composite constraints, ie. " in this situation"
	message   string // fixed message, used instead of the generated one
}

// uniqueConstraints lists the unique constraints of the schema which can be violated through the API
var uniqueConstraints = map[string]uniqueConstraint{
	"model_v1_name_key":                                    {resource: "a model", field: "name"},
	"fact_definition_v1_name_key":                          {resource: "a fact", field: "name"},
	"situation_definition_v1_name_key":                     {resource: "a situation", field: "name"},
	"rules_v1_name_key":                                    {resource: "a rule", field: "name"},
	"roles_v4_name_key":                                    {resource: "a role", field: "name"},
	"users_v4_login_key":                                   {resource: "a user", field: "login"},
	"users_v1_login_key":                                   {resource: "a user", field: "login"},
	"user_groups_v1_name_key":                              {resource: "a user group", field: "name"},
	"mail_templates_v1_name_key":                           {resource: "a mail template", field: "name"},
	"connectors_config_v1_connector_id_key":                {resource: "a connector configuration", field: "connector id"},
	"unique_name_color":                                    {resource: "a tag", field: "name", trimEnd: 1, scope: " with the same color"},
	"variables_config_v1_scope_key_unique":                 {resource: "a variable", field: "key", trimStart: 1, scope: " in this scope"},
	"unq_situation_template_instances_v1_situationid_name": {resource: "a template instance", field: "name", trimStart: 1, scope: " in this situation"},
	"unq_functional_situation_name_parent":                 {resource: "a functional situation", field: "name", trimStart: 1, scope: " under the same parent"},
	"unq_external_config_folder_name_parent":               {resource: "a folder", field: "name", trimStart: 1, scope: " in the same parent folder"},
	"unq_name_rootcauseid":                                 {resource: "an action", field: "name", trimEnd: 1, scope: " for this root cause"},
	"unq_name_situationid_ruleid":                          {resource: "a root cause", field: "name", trimEnd: 2, scope: " for this situation and rule"},
	"unique_default_true":                                  {message: "another elasticsearch configuration is already the default one"},
}

// uniqueViolationDetail matches the detail of a unique violation, ie. "Key (name)=(my model) already exists."
var uniqueViolationDetail = regexp.MustCompile(`^Key \((.*)\)=\((.*)\) already exists\.$`)

// UniqueViolationMessage returns a message explaining which resource already exists if the error is a
// unique violation (code 23505), ie. `a model named "my model" already exists`
func UniqueViolationMessage(err error) (string, bool) {
	pqErr := UniqueViolation(err)
	if pqErr == nil {
		return "", false
	}

	constraint, ok := uniqueConstraints[pqErr.Constraint]
	if !ok {
		if pqErr.Detail != "" {
			return "a resource with the same values already exists: " + pqErr.Detail, true
		}
		return "a resource with the same values already exists", true
	}
	if constraint.message != "" {
		return constraint.message, true
	}

	value, found := uniqueViolationValue(pqErr.Detail, constraint.trimStart, constraint.trimEnd)
	switch {
	case !found:
		return fmt.Sprintf("%s with this %s already exists%s", constraint.resource, constraint.field, constraint.scope), true
	case constraint.field == "name":
		return fmt.Sprintf("%s named %q already exists%s", constraint.resource, value, constraint.scope), true
	default:
		return fmt.Sprintf("%s with the %s %q already exists%s", constraint.resource, constraint.field, value, constraint.scope), true
	}
}

// uniqueViolationValue extracts the value of the unique field from the detail of a unique violation
func uniqueViolationValue(detail string, trimStart, trimEnd int) (string, bool) {
	matches := uniqueViolationDetail.FindStringSubmatch(detail)
	if matches == nil {
		return "", false
	}
	values := strings.Split(matches[2], ", ")
	if len(values) <= trimStart+trimEnd {
		return "", false
	}
	return strings.Join(values[trimStart:len(values)-trimEnd], ", "), true
}

// stringTooLongLength matches the maximum length in the message of a string data right truncation,
// ie. "value too long for type character varying(100)"
var stringTooLongLength = regexp.MustCompile(`character varying\((\d+)\)`)

// StringTooLongMessage returns a message stating the maximum length if the error is a string data right
// truncation (code 22001), ie. a value longer than its varchar column (the column is not given by the database)
func StringTooLongMessage(err error) (string, bool) {
	pqErr, ok := errors.AsType[*pq.Error](err)
	if !ok || pqErr.Code != "22001" {
		return "", false
	}
	if matches := stringTooLongLength.FindStringSubmatch(pqErr.Message); matches != nil {
		return fmt.Sprintf("a value is too long, it must not exceed %s characters", matches[1]), true
	}
	return "a value is too long", true
}

// ForeignKeyViolation checks if the error is of code 23503
func ForeignKeyViolation(err error) *pq.Error {
	if pqerr, ok := errors.AsType[*pq.Error](err); ok && pqerr.Code == "23503" {
		return pqerr
	}
	return nil
}

// CheckRowAffected checks if the number of rows affected by a query is the expected number
func CheckRowAffected(result sql.Result, nbRows int64) error {
	i, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if i != nbRows {
		return ErrNoRowDeleted
	}
	return nil
}

// ScanFirst scans the first row of a sql.Rows and returns the result
func ScanFirst[T any](rows *sql.Rows, scan func(rows *sql.Rows) (T, error)) (T, bool, error) {
	if rows.Next() {
		obj, err := scan(rows)
		return obj, err == nil, err
	}
	var a T
	return a, false, nil
}

// ScanAll scans all the rows of the given rows and returns a slice of DataSource
func ScanAll[T any](rows *sql.Rows, scan func(rows *sql.Rows) (T, error)) ([]T, error) {
	objs := make([]T, 0)
	for rows.Next() {
		obj, err := scan(rows)
		if err != nil {
			zap.L().Warn("scan error", zap.Error(err))
			return []T{}, err
		}
		objs = append(objs, obj)
	}
	return objs, nil
}

// ScanFirstStruct scans the first row of a sql.Rows and returns the result
func ScanFirstStruct[T any](rows *sql.Rows) (T, bool, error) {
	var results []T
	err := sqlx.StructScan(rows, &results)
	if err != nil {
		var a T
		return a, false, err
	}

	if len(results) == 0 {
		var a T
		return a, false, nil
	}

	return results[0], true, nil
}

// ScanAllStruct scans all the rows of the given rows and returns a slice of DataSource
func ScanAllStruct[T any](rows *sql.Rows) ([]T, error) {
	var results []T
	err := sqlx.StructScan(rows, &results)
	if err != nil {
		return []T{}, err
	}
	if results == nil {
		results = make([]T, 0)
	}
	return results, nil
}
