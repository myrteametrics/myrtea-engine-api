package handler

import (
	"fmt"
	"net/http"

	"github.com/myrteametrics/myrtea-engine-api/v5/internal/evaluator"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"
	"github.com/myrteametrics/myrtea-sdk/v5/expression"
	"go.uber.org/zap"

	"encoding/json"
	"errors"
)

// EvaluateExpression godoc
//
//	@Id				EvaluateExpression
//
//	@Summary		EvaluateExpression an expression with variables
//	@Description	EvaluateExpression an expression with variables and return the result
//	@Tags			Expressions
//	@Accept			json
//	@Produce		json
//	@Param			request	body	any	true	"Expression and variables"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	string				"evaluated expression"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/engine/expression/evaluate [post]
func EvaluateExpression(w http.ResponseWriter, r *http.Request) {
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeTemplate, permissions.All, permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var request map[string]interface{}
	var body interface{} = ""

	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		zap.L().Error("Error on unmarshalling evaluation request", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		body = "Error on unmarshalling evaluation request"
	}

	exprInterface, ok := request["expression"]
	if !ok {
		body = "Missing parameter expression"
		httputil.Error(w, r, httputil.ErrAPIMissingParam, errors.New("missing parameter: expression"))
	}
	expr, ok := exprInterface.(string)
	if !ok {
		body = "Invalid parameter expression"
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, errors.New("invalid parameter: expression is not a string"))
	}

	varsInterface, ok := request["variables"]
	if !ok {
		varsInterface = make(map[string]interface{})
	}
	vars, ok := varsInterface.(map[string]interface{})
	if !ok {
		body = "Invalid parameter variables"
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, errors.New("Invalid parameter variables"))
	}

	if body == "" {
		body, err = expression.Process(expression.LangEval, expr, vars)
		if err != nil {
			zap.L().Error("Error evaluating expression", zap.Error(err), zap.String("expression", expr), zap.Any("variables", vars))
			body = "Unable to evaluate this expression"
			httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		}
	}

	response := map[string]interface{}{}
	response["body"] = body
	httputil.JSON(w, r, response)
	return
}

// ValidateExpressionSyntax godoc
//
//	@Id				ValidateExpressionSyntax
//
//	@Summary		Check the syntax of an expression
//	@Description	Parse an expression with the evaluation language, without evaluating it, as the rule validation does.
//	@Description	A well-formed request always gets a 200: an invalid expression is reported with valid=false and its errors.
//	@Description	Lines and columns are 1-based and count characters (Unicode code points), not bytes; endLine/endColumn
//	@Description	point just after the offending token. The position is 0 when it cannot be read from the parser message.
//	@Description	Unknown variables, unknown functions and argument counts are only checked at evaluation, so they are not reported.
//	@Description	An empty or blank expression is invalid, as the engine cannot evaluate it.
//	@Tags			Expressions
//	@Accept			json
//	@Produce		json
//	@Param			request	body	evaluator.SyntaxValidationRequest	true	"Expression to check"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	evaluator.SyntaxValidationResult	"validation result"
//	@Failure		400	{object}	httputil.APIError					"Bad Request"
//	@Router			/engine/expression/validate [post]
func ValidateExpressionSyntax(w http.ResponseWriter, r *http.Request) {
	// Parsing reads no data: like the other validation routes, any authenticated user can call it
	var request evaluator.SyntaxValidationRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		zap.L().Warn("Decode expression validation request", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}
	if request.Expression == nil {
		httputil.Error(w, r, httputil.ErrAPIMissingParam, errors.New("missing parameter: expression"))
		return
	}

	syntaxErrors := evaluator.ValidateSyntax(*request.Expression)
	httputil.JSON(w, r, evaluator.SyntaxValidationResult{
		Valid:  len(syntaxErrors) == 0,
		Errors: syntaxErrors,
	})
}

// ScanExpression godoc
//
//	@Id				ScanExpression
//
//	@Summary		ScanExpression an expression with variables
//	@Description	ScanExpression an expression with variables and return the result
//	@Tags			Expressions
//	@Accept			json
//	@Produce		json
//	@Param			request	body	any	true	"Expression and optional variables"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	string				"evaluated expression and list of variables"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/engine/expression/scan [post]
func ScanExpression(w http.ResponseWriter, r *http.Request) {
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeTemplate, permissions.All, permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var request map[string]interface{}
	var body interface{} = ""
	var foundVariables []string
	ok2 := false

	err := json.NewDecoder(r.Body).Decode(&request)
	if err != nil {
		zap.L().Error("Error on unmarshalling evaluation request", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		body = "Error on unmarshalling evaluation request"
	}

	exprInterface, ok := request["expression"]
	if !ok {
		body = "Parameter expression is missing"
	}
	expr, ok := exprInterface.(string)
	if !ok {
		body = "Invalid parameter expression"
	}

	varsInterface, ok := request["variables"]
	if !ok {
		varsInterface = make(map[string]interface{})
	}
	vars, ok := varsInterface.(map[string]interface{})
	if !ok {
		vars = make(map[string]interface{})
	}

	if body == "" {
		foundVariables, body, err = evaluator.ScanExpression(expr, vars, true)
		if err != nil {
			zap.L().Error("Error evaluating expression", zap.Error(err), zap.String("expression", expr), zap.Any("variables", vars))
			body = err
		}
		ok2 = err == nil
	}

	response := map[string]interface{}{}
	response["body"] = fmt.Sprintf("%v", body)
	response["variables"] = foundVariables
	response["ok"] = ok2
	httputil.JSON(w, r, response)
	return
}
