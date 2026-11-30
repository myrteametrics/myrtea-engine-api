package situation

import (
	"time"

	"go.uber.org/zap"

	"github.com/myrteametrics/myrtea-sdk/v5/expression"
)

// shouldParseForEvaluation checks if the expression should be parsed for evaluation
func shouldParseForEvaluation(translateOpt ...bool) bool {
	if len(translateOpt) > 0 {
		return translateOpt[0]
	}
	return true
}

// evalParameters evaluates the parameters of a situation instance using gval; values that are not strings are kept as is
func evalParameters(m map[string]interface{}, ts time.Time) {

	variable := make(map[string]interface{})
	for key, value := range expression.GetDateKeywords(ts) {
		variable[key] = value
	}
	for key, value := range m {
		expr, ok := value.(string)
		if !ok {
			// Only strings hold expressions: another value (which the API refuses to save) is kept as is,
			// so that a stored configuration holding one still loads
			zap.L().Debug("Parameter value is not an expression, kept as is", zap.String("key", key), zap.Any("value", value))
			continue
		}
		translate, err := expression.Process(expression.LangEval, expr, variable)

		if err != nil {
			zap.L().Error("Error: Unrecognized global variable in this parameter", zap.Any("key", key),
				zap.Any("value", value), zap.Error(err))
		} else {
			m[key] = translate
		}
	}

}
