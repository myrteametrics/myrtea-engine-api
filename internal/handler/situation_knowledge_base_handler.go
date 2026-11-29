package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/evaluator"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/history"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	situation2 "github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/variablesconfig"
	"go.uber.org/zap"
)

// readLastFactResult reads the last stored result of a fact; it is replaced by the tests
var readLastFactResult history.LastFactResultReader = func(situationID int64, instanceID int64, factID int64) (history.HistoryFactsV4, bool, error) {
	return history.S().GetHistoryFactLast(situationID, instanceID, factID)
}

// GetSituationKnowledgeBase godoc
//
//	@Id				GetSituationKnowledgeBase
//
//	@Summary		Get the knowledge base the rules of a situation would see
//	@Description	Rebuild the knowledge base the rule engine would see for a situation, or an instance of a template
//	@Description	situation, from the last stored result of each fact: facts, evaluated situation then instance
//	@Description	parameters, date keywords at the given time and expression facts evaluated in order, plus the global
//	@Description	variables (global_<key>) when the user can list the configuration variables (otherwise globalVariables
//	@Description	is null and they are not merged). Read only: no Elasticsearch query, no rule run, no write.
//	@Description	A fact without stored result is listed in factSources with found=false and is absent from the knowledge base.
//	@Description	Not included: baseline results (_baseline_mp), rule default parameters and values set by "set" actions.
//	@Tags			Situations
//	@Produce		json
//	@Param			id			path	int		true	"Situation ID"
//	@Param			instanceid	query	int		false	"Situation instance ID, required for a template situation"
//	@Param			time		query	string	false	"Time of the date keywords, now by default: RFC3339 date, with or without milliseconds (2006-01-02T15:04:05.000Z07:00); URL-encode the + of an offset as %2B"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	history.KnowledgeBasePreview	"knowledge base"
//	@Failure		400	{object}	httputil.APIError				"Bad Request"
//	@Failure		403	{object}	httputil.APIError				"Forbidden"
//	@Failure		404	{object}	httputil.APIError				"Not Found"
//	@Failure		500	{object}	httputil.APIError				"Internal Server Error"
//	@Router			/engine/situations/{id}/knowledge-base [get]
func GetSituationKnowledgeBase(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	situationID, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		zap.L().Warn("Error on parsing situation id", zap.String("situationID", id), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}
	instanceID, err := QueryParamToOptionalInt64(r, "instanceid", 0)
	if err != nil {
		zap.L().Warn("Error on parsing instance id", zap.String("instanceid", r.URL.Query().Get("instanceid")), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}
	t, err := QueryParamToOptionalTime(r, "time", time.Now())
	if err != nil {
		zap.L().Warn("Parse input time", zap.Error(err), zap.String("rawTime", r.URL.Query().Get("time")))
		httputil.Error(w, r, httputil.ErrAPIParsingDateTime, err)
		return
	}

	// Same permission as reading the last history of the situation (/search/last)
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeSituation, strconv.FormatInt(situationID, 10), permissions.ActionSearch)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	s, found, err := situation2.R().Get(situationID)
	if err != nil {
		zap.L().Error("Cannot retrieve situation", zap.Int64("situationID", situationID), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, errors.New("situation not found"))
		return
	}
	if s.IsTemplate {
		if instanceID == 0 {
			httputil.Error(w, r, httputil.ErrAPIMissingParam, errors.New("missing parameter: instanceid is required for a template situation"))
			return
		}
		instance, found, err := situation2.R().GetTemplateInstance(instanceID)
		if err != nil {
			zap.L().Error("Cannot retrieve situation instance", zap.Int64("instanceID", instanceID), zap.Error(err))
			httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
			return
		}
		if !found || instance.SituationID != situationID {
			httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, errors.New("situation instance not found"))
			return
		}
	} else if instanceID != 0 {
		httputil.Error(w, r, httputil.ErrAPIUnexpectedParamValue, errors.New("instanceid is only allowed for a template situation"))
		return
	}

	// Global variables are only shown to the users who can list them
	var globals map[string]interface{}
	if userCtx.HasPermission(permissions.New(permissions.TypeConfig, permissions.All, permissions.ActionList)) {
		stored, err := variablesconfig.R().GetAllAsMap()
		if err != nil {
			zap.L().Error("Cannot retrieve global variables", zap.Error(err))
			httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
			return
		}
		globals = evaluator.PrefixGlobalVariables(stored)
	}

	preview, err := history.BuildKnowledgeBasePreview(situationID, instanceID, t, readLastFactResult, globals)
	if err != nil {
		zap.L().Error("Cannot build the knowledge base", zap.Int64("situationID", situationID), zap.Int64("instanceID", instanceID), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}

	httputil.JSON(w, r, preview)
}
