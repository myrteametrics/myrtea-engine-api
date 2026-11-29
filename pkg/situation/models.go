package situation

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/apierrors"
	"github.com/myrteametrics/myrtea-sdk/v5/expression"
)

// NameMaxLength is the maximum number of characters of a situation or template instance name (varchar(100) in database)
const NameMaxLength = 100

var errNameTooLong = apierrors.TooLong("name", NameMaxLength)

// Situation is a struct used to represent a situation (or an ensemble of fact)
type Situation struct {
	ID              int64                  `json:"id,omitempty"`
	Name            string                 `json:"name"`
	Facts           []int64                `json:"facts"`
	CalendarID      int64                  `json:"calendarId"`
	Parameters      map[string]interface{} `json:"parameters"`
	ExpressionFacts []ExpressionFact       `json:"expressionFacts"`
	IsTemplate      bool                   `json:"isTemplate"`
	IsObject        bool                   `json:"isObject"`
}

type SituationOverview struct {
	ID                int64               `json:"id"`
	Name              string              `json:"name"`
	Tags              []int64             `json:"tags"`
	IsTemplate        bool                `json:"isTemplate"`
	InstanceTemplates []SituationOverview `json:"instanceTemplates,omitempty"`
}

// ExpressionFact represent a custom calculated fact based on gval expression
type ExpressionFact struct {
	Name       string `json:"name"`
	Expression string `json:"expression"`
}

// IsValid checks if an situation definition is valid and has no missing mandatory fields
func (s Situation) IsValid() (bool, error) {
	if s.Name == "" {
		return false, apierrors.Missing("Name")
	}
	if utf8.RuneCountInString(s.Name) > NameMaxLength {
		return false, errNameTooLong
	}
	if s.Facts == nil {
		return false, apierrors.Missing("Facts")
	}
	if len(s.Facts) <= 0 {
		return false, apierrors.Missing("Facts")
	}

	if err := validateParameters(s.Parameters); err != nil {
		return false, err
	}

	return true, nil
}

// MarshalJSON marshals a Situation as a json object
func (s Situation) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		ID              int64                  `json:"id,omitempty"`
		Name            string                 `json:"name"`
		Facts           []int64                `json:"facts"`
		ExpressionFacts []ExpressionFact       `json:"expressionFacts"`
		CalendarID      int64                  `json:"calendarId"`
		Parameters      map[string]interface{} `json:"parameters"`
		IsTemplate      bool                   `json:"isTemplate"`
		IsObject        bool                   `json:"isObject"`
	}{
		ID:              s.ID,
		Name:            s.Name,
		Facts:           s.Facts,
		ExpressionFacts: s.ExpressionFacts,
		CalendarID:      s.CalendarID,
		Parameters:      s.Parameters,
		IsTemplate:      s.IsTemplate,
		IsObject:        s.IsObject,
	})
}

// TemplateInstance is a struct used to represent a situation template instance
type TemplateInstance struct {
	ID                  int64                  `json:"id"`
	Name                string                 `json:"name"`
	SituationID         int64                  `json:"situationId"`
	Parameters          map[string]interface{} `json:"parameters"`
	CalendarID          int64                  `json:"calendarId"`
	EnableDependsOn     bool                   `json:"enableDependsOn"`
	DependsOnParameters map[string]string      `json:"dependsOnParameters"`
}

type SituationWithInstances struct {
	Situation Situation          `json:"situation"`
	Instances []TemplateInstance `json:"instances"`
}

// IsValid checks if an situation template definition is valid and has no missing mandatory fields
func (s TemplateInstance) IsValid() (bool, error) {
	if s.Name == "" {
		return false, apierrors.Missing("Name")
	}
	if utf8.RuneCountInString(s.Name) > NameMaxLength {
		return false, errNameTooLong
	}

	if err := validateParameters(s.Parameters); err != nil {
		return false, err
	}

	return true, nil
}

// validateParameters checks that every parameter value is a string holding an expression that evaluates
// without variables. The message keeps the form "the value of the key K could not be evaluated" that clients read.
func validateParameters(parameters map[string]interface{}) error {
	for key, value := range parameters {
		expr, ok := value.(string)
		if !ok {
			return apierrors.Errorf(apierrors.KeyValidationExpressionNotEvaluable, apierrors.Params{"key": key}, "parameters: the value of the key %s could not be evaluated: it must be a string holding an expression, got %T", key, value)
		}
		if _, err := expression.Process(expression.LangEval, expr, map[string]interface{}{}); err != nil {
			return apierrors.Errorf(apierrors.KeyValidationExpressionNotEvaluable, apierrors.Params{"key": key}, "parameters: the value of the key %s could not be evaluated: %w", key, err)
		}
	}
	return nil
}
