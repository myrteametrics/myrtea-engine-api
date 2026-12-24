package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/elastic/go-elasticsearch/v8/typedapi/core/search"
	"github.com/go-chi/chi/v5"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/evaluator"
	"github.com/myrteametrics/myrtea-engine-api/v5/internal/model"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/fact"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/reader"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/security/permissions"
	situation2 "github.com/myrteametrics/myrtea-engine-api/v5/pkg/situation"
	"github.com/myrteametrics/myrtea-engine-api/v5/pkg/utils/httputil"
	ttlcache "github.com/myrteametrics/myrtea-sdk/v5/cache"
	"github.com/myrteametrics/myrtea-sdk/v5/elasticsearch"
	"github.com/myrteametrics/myrtea-sdk/v5/engine"
	"github.com/myrteametrics/myrtea-sdk/v5/expression"
	"github.com/myrteametrics/myrtea-sdk/v5/repositories/variablesconfig"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
)

type executeFactFunc func(ti time.Time, f engine.Fact, situationID int64, situationInstanceID int64,
	parameters map[string]interface{}, nhit int, offset int, update bool) (*reader.WidgetData, error)

var errTooManyExecutions = errors.New("too many fact executions in progress")

// FactExecuteHandler serves POST /engine/facts/execute, with an optional short-lived result cache
// and an optional limit of concurrent executions. Both are local to the instance.
type FactExecuteHandler struct {
	cache      *ttlcache.Cache // nil when the cache is disabled
	ttl        time.Duration   // lifetime of a cached result, and width of the time buckets of the cache keys
	maxHits    int             // results with more hits are not cached
	maxBytes   int             // results larger than this once encoded in JSON are not cached, 0 disables the limit
	maxEntries int             // the SDK cache has no size limit of its own
	group      singleflight.Group
	execute    executeFactFunc
	stats      factExecuteCacheStats

	maxConcurrent int64        // 0 disables the limit
	running       atomic.Int64 // executions in progress
	peakRunning   atomic.Int64 // highest value of running since the last stats log
}

// factExecuteCacheStats counts what happened since the last time it was logged
type factExecuteCacheStats struct {
	hits             atomic.Int64 // served from the cache
	shared           atomic.Int64 // served by the execution of an identical concurrent request
	misses           atomic.Int64 // executed on Elasticsearch
	notStoredFull    atomic.Int64 // misses not cached because the cache was full
	notStoredTooMany atomic.Int64 // misses not cached because they had more than maxHits hits
	notStoredTooBig  atomic.Int64 // misses not cached because they were larger than maxBytes
	rejected         atomic.Int64 // rejected because too many executions were in progress
}

const factExecuteCacheStatsPeriod = time.Minute

// NewFactExecuteHandler returns a new FactExecuteHandler. A zero or negative ttl disables the cache.
// maxHits, maxBytes and maxEntries bound the memory used by the cache. A zero or negative maxBytes
// disables the size limit. A zero or negative maxConcurrent disables the limit of concurrent executions.
func NewFactExecuteHandler(ttl time.Duration, maxHits int, maxBytes int, maxEntries int, maxConcurrent int) *FactExecuteHandler {
	h := &FactExecuteHandler{execute: fact.ExecuteFact, maxHits: maxHits, maxBytes: max(maxBytes, 0),
		maxEntries: maxEntries, maxConcurrent: int64(max(maxConcurrent, 0))}
	if ttl > 0 {
		h.ttl = ttl
		h.cache = ttlcache.NewCache(ttl)
		zap.L().Info("Fact execute cache enabled",
			zap.Duration("ttl", ttl), zap.Int("maxHits", maxHits), zap.Int("maxBytes", h.maxBytes),
			zap.Int("maxEntries", maxEntries),
			zap.Int64("maxConcurrent", h.maxConcurrent))
	} else {
		zap.L().Info("Fact execute cache disabled", zap.Int64("maxConcurrent", h.maxConcurrent))
	}
	go func() {
		for range time.Tick(factExecuteCacheStatsPeriod) {
			h.logCacheStats()
		}
	}()
	return h
}

// logCacheStats logs and resets the cache counters. Nothing is logged without any request.
func (h *FactExecuteHandler) logCacheStats() {
	hits, shared, misses := h.stats.hits.Swap(0), h.stats.shared.Swap(0), h.stats.misses.Swap(0)
	full, tooMany, tooBig := h.stats.notStoredFull.Swap(0), h.stats.notStoredTooMany.Swap(0), h.stats.notStoredTooBig.Swap(0)
	rejected, peak := h.stats.rejected.Swap(0), h.peakRunning.Swap(0)
	requests := hits + shared + misses + rejected
	if requests == 0 {
		return
	}
	entries := 0
	if h.cache != nil {
		// Includes the expired entries which are not cleaned up yet
		entries = h.cache.Count()
	}
	zap.L().Info("Fact execute cache stats",
		zap.Int64("requests", requests),
		zap.Int64("hits", hits),
		zap.Int64("shared", shared),
		zap.Int64("misses", misses),
		zap.Int64("savedPercent", 100*(hits+shared)/requests),
		zap.Int64("notStoredCacheFull", full),
		zap.Int64("notStoredTooManyHits", tooMany),
		zap.Int64("notStoredTooBig", tooBig),
		zap.Int("entries", entries),
		zap.Int("maxEntries", h.maxEntries),
		zap.Int64("rejected", rejected),
		zap.Int64("peakConcurrent", peak),
		zap.Int64("maxConcurrent", h.maxConcurrent))
}

// GetFacts godoc
//
//	@Id				GetFacts
//
//	@Summary		Get all fact definitions
//	@Description	Get all fact definitions
//	@Tags			Facts
//	@Produce		json
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{array}		engine.Fact			"List of fact definitions"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/engine/facts [get]
func GetFacts(w http.ResponseWriter, r *http.Request) {
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, permissions.All, permissions.ActionList)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var facts map[int64]engine.Fact
	var err error
	if userCtx.HasPermission(permissions.New(permissions.TypeFact, permissions.All, permissions.ActionGet)) {
		facts, err = fact.R().GetAll()
	} else {
		resourceIDs := userCtx.GetMatchingResourceIDsInt64(permissions.New(permissions.TypeFact, permissions.All, permissions.ActionGet))
		facts, err = fact.R().GetAllByIDs(resourceIDs)
	}
	if err != nil {
		zap.L().Error("Error getting facts", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}

	factsSlice := make([]engine.Fact, 0)
	for _, f := range facts {
		factsSlice = append(factsSlice, f)
	}

	sort.SliceStable(factsSlice, func(i, j int) bool {
		return factsSlice[i].ID < factsSlice[j].ID
	})

	httputil.JSON(w, r, factsSlice)
}

// GetFact godoc
//
//	@Id				GetFact
//
//	@Summary		Get a fact definition
//	@Description	Get a fact definition
//	@Tags			Facts
//	@Produce		json
//	@Param			id	path	int	true	"Fact ID"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	engine.Fact			"Fact definition"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Router			/engine/facts/{id} [get]
func GetFact(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	idFact, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		zap.L().Warn("Error on parsing fact id", zap.String("factID", id), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, strconv.FormatInt(idFact, 10), permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	f, found, err := fact.R().Get(idFact)
	if err != nil {
		zap.L().Error("Cannot retrieve fact", zap.Int64("factID", idFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Warn("fact does not exists", zap.Int64("factID", idFact))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
		return
	}

	httputil.JSON(w, r, f)
}

// ValidateFact godoc
//
//	@Id				ValidateFact
//
//	@Summary		Validate a new fact definition
//	@Description	Validate a new fact definition
//	@Tags			Facts
//	@Accept			json
//	@Produce		json
//	@Param			fact	body	interface{}	true	"Fact definition (json)"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	engine.Fact			"Fact definition"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/engine/facts/validate [post]
func ValidateFact(w http.ResponseWriter, r *http.Request) {

	var newFact engine.Fact
	err := json.NewDecoder(r.Body).Decode(&newFact)
	if err != nil {
		zap.L().Warn("Fact definition json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}

	if ok, err := newFact.IsValid(); !ok {
		zap.L().Warn("Fact definition json is invalid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}
	if err := checkNameLength(newFact.Name); err != nil {
		zap.L().Warn("Name is too long", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	httputil.JSON(w, r, newFact)
}

// PostFact godoc
//
//	@Id				PostFact
//
//	@Summary		Create a new fact definition
//	@Description	Create a new fact definition
//	@Tags			Facts
//	@Accept			json
//	@Produce		json
//	@Param			fact	body	interface{}	true	"Fact definition (json)"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	engine.Fact			"Fact definition"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/engine/facts [post]
func PostFact(w http.ResponseWriter, r *http.Request) {

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, permissions.All, permissions.ActionCreate)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var newFact engine.Fact
	err := json.NewDecoder(r.Body).Decode(&newFact)
	if err != nil {
		zap.L().Warn("Fact definition json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}

	if ok, err := newFact.IsValid(); !ok {
		zap.L().Warn("Fact definition json is invalid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}
	if err := checkNameLength(newFact.Name); err != nil {
		zap.L().Warn("Name is too long", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	newFactID, err := fact.R().Create(newFact)
	if err != nil {
		zap.L().Error("Error while creating the Fact", zap.Any("fact", newFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBInsertFailed, err)
		return
	}

	f, found, err := fact.R().Get(newFactID)
	if err != nil {
		zap.L().Error("Error while fetch the created fact", zap.Any("newfactID", newFactID), zap.Any("newfact", newFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Error("Fact cannot be found after creation", zap.Any("newfactID", newFactID), zap.Any("newfact", newFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFoundAfterInsert, fmt.Errorf("Resouce with id %d not found after creation", newFactID))
		return
	}

	httputil.JSON(w, r, f)
}

// PutFact godoc
//
//	@Id				PutFact
//
//	@Summary		Create or remplace a fact definition
//	@Description	Create or remplace a fact definition
//	@Tags			Facts
//	@Accept			json
//	@Produce		json
//	@Param			id		path	int			true	"Fact ID"
//	@Param			fact	body	interface{}	true	"Fact definition (json)"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	engine.Fact			"Fact definition"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Failure		500	{object}	httputil.APIError	"Internal Server Error"
//	@Router			/engine/facts/{id} [put]
func PutFact(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	idFact, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		zap.L().Warn("Error on parsing fact id", zap.String("factID", id), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, strconv.FormatInt(idFact, 10), permissions.ActionUpdate)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var newFact engine.Fact
	err = json.NewDecoder(r.Body).Decode(&newFact)
	if err != nil {
		zap.L().Warn("Fact definition json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}
	newFact.ID = idFact

	if ok, err := newFact.IsValid(); !ok {
		zap.L().Warn("Fact definition json is invalid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}
	if err := checkNameLength(newFact.Name); err != nil {
		zap.L().Warn("Name is too long", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	err = fact.R().Update(idFact, newFact)
	if err != nil {
		zap.L().Error("Error while updating the Fact", zap.Int64("idFact", idFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBUpdateFailed, err)
		return
	}

	f, found, err := fact.R().Get(idFact)
	if err != nil {
		zap.L().Error("Error while fetch the created fact", zap.Any("factID", idFact), zap.Any("newfact", newFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Error("Error while creating the Fact", zap.Any("factID", idFact), zap.Any("newfact", newFact), zap.Error(errors.New("fact not properly created")))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFoundAfterInsert, fmt.Errorf("Resouce with id %d not found after update", idFact))
		return
	}

	httputil.JSON(w, r, f)
}

// DeleteFact godoc
//
//	@Id				DeleteFact
//
//	@Summary		Delete a fact definition
//	@Description	Delete a fact definition
//	@Tags			Facts
//	@Produce		json
//	@Param			id	path	int	true	"Fact ID"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	"Status OK"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Router			/engine/facts/{id} [delete]
func DeleteFact(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	idFact, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		zap.L().Warn("Error on parsing fact id", zap.String("factID", id), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, strconv.FormatInt(idFact, 10), permissions.ActionDelete)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	err = fact.R().Delete(idFact)
	if err != nil {
		zap.L().Error("Error while deleting the Fact", zap.Int64("factID", idFact), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBDeleteFailed, err)
		return
	}

	httputil.OK(w, r)
}

// ExecuteFact godoc
//
//	@Id				ExecuteFact
//
//	@Summary		Execute a fact with a given timestamp
//	@Description	Execute a fact with a given timestamp (This route is deprecated. Please use POST /engine/facts/execute instead.)
//	@Tags			Facts
//	@Produce		json
//	@Param			id				path	int		true	"Fact ID"
//	@Param			byName			query	string	false	"Find fact by it's name"
//	@Param			time			query	string	false	"Timestamp used for the fact execution"
//	@Param			nhit			query	int		false	"Hit per page"
//	@Param			offset			query	int		false	"Offset number"
//	@Param			placeholders	query	string	false	"Placeholders (format: key1:value1,key2:value2)"
//	@Param			debug			query	string	false	"Debug true/false"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	reader.WidgetData	"Widget Data"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Deprecated		true
//	@Router			/engine/facts/{id}/execute [get]
//
// Deprecated: Use ExecuteFactOrGetHits instead.
func ExecuteFact(w http.ResponseWriter, r *http.Request) {

	t, err := QueryParamToOptionalTime(r, "time", time.Now())
	if err != nil {
		zap.L().Warn("Parse input time", zap.Error(err), zap.String("rawTime", r.URL.Query().Get("time")))
		httputil.Error(w, r, httputil.ErrAPIParsingDateTime, err)
		return
	}

	nhit, err := QueryParamToOptionalInt(r, "nhit", 0)
	if err != nil {
		zap.L().Warn("Parse input nhit", zap.Error(err), zap.String("rawNhit", r.URL.Query().Get("nhit")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	offset, err := QueryParamToOptionalInt(r, "offset", 0)
	if err != nil {
		zap.L().Warn("Parse input offset", zap.Error(err), zap.String("raw offset", r.URL.Query().Get("offset")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	placeholders, err := QueryParamToOptionalKeyValues(r, "placeholders", make(map[string]interface{}))
	if err != nil {
		zap.L().Warn("Parse input placeholders", zap.Error(err), zap.String("raw placeholders", r.URL.Query().Get("placeholders")))
		httputil.Error(w, r, httputil.ErrAPIParsingKeyValue, err)
		return
	}

	byName := false
	_byName := r.URL.Query().Get("byName")
	if _byName == "true" {
		byName = true
	}

	id := chi.URLParam(r, "id")
	f, apiError, err := lookupFact(byName, id)
	if err != nil {
		httputil.Error(w, r, apiError, err)
		return
	}

	// Might be a security Issue (because we lookup for the fact ID / Name before any control)
	// Should be better to just remove the "lookup by name" feature (which is not used anymore, and has no sense in this API)
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, strconv.FormatInt(f.ID, 10), permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	data, err := fact.ExecuteFact(t, f, 0, 0, placeholders, nhit, offset, false)
	if err != nil {
		zap.L().Error("Cannot execute fact", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIElasticSelectFailed, err)
		return
	}

	httputil.JSON(w, r, data)
}

// ExecuteFactOrGetHits godoc
//
//	@Id				ExecuteFactOrGetHits
//
//	@Summary		Execute a fact and restitue the hits
//	@Description	Execute a fact and restitue the hits
//	@Tags			Facts
//	@Accept			json
//	@Produce		json
//	@Param			request	body	model.FactHitsReq	true	"Request parameters"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	reader.WidgetData	"Widget Data"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Router			/engine/facts/execute [POST]
func (h *FactExecuteHandler) ExecuteFactOrGetHits(w http.ResponseWriter, r *http.Request) {
	var request model.FactHitsReq
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		zap.L().Error("Failed to decode request body", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIUnexpectedParamValue, err)
		return
	}

	if err := request.Process(); err != nil {
		zap.L().Error("Failed to validate request body", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIUnexpectedParamValue, err)
		return
	}

	var f engine.Fact
	var found bool

	f, found, err := fact.R().Get(request.FactId)
	if err != nil {
		zap.L().Error("Error while fetching fact", zap.Int64("factid", request.FactId), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Warn("Fact does not exists", zap.Int64("factid", request.FactId))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
		return
	}

	if f.IsObject {
		zap.L().Warn("Fact is an object fact", zap.Int64("factid", request.FactId))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, fmt.Errorf("service not supported on fact object"))
		return
	}

	if f.Intent.Operator == engine.Delete {
		zap.L().Warn("Fact is a delete fact", zap.Int64("factid", request.FactId))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, fmt.Errorf("service not supported on delete fact"))
		return
	}

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, strconv.FormatInt(request.FactId, 10), permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var data *reader.WidgetData
	placeholders := make(map[string]interface{})

	if f.IsTemplate && request.SituationId > 0 {
		situation, found, err := situation2.R().Get(request.SituationId, true)
		if err != nil {
			zap.L().Error("Cannot retrieve situation", zap.Int64("situationID", request.SituationId), zap.Error(err))
			httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
			return
		}
		if !found {
			zap.L().Warn("Situation does not exists", zap.Int64("situationID", request.SituationId))
			httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
			return
		}

		for key, param := range situation.Parameters {
			placeholders[key] = param
		}

		if request.SituationInstanceId > 0 {
			situationInstance, found, err := situation2.R().GetTemplateInstance(request.SituationInstanceId, true)
			if err != nil {
				zap.L().Error("Cannot retrieve situation Instance", zap.Int64("situationInstanceID", request.SituationInstanceId), zap.Error(err))
				httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
				return
			}
			if !found {
				zap.L().Warn("Situation Instance does not exists", zap.Int64("situationInstanceID", request.SituationInstanceId))
				httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
				return
			}
			if situationInstance.SituationID != request.SituationId {
				zap.L().Warn("Situation Instance does not belong to the situation", zap.Int64("situationInstanceID", request.SituationInstanceId),
					zap.Int64("situationID", request.SituationId))
				httputil.Error(w, r, httputil.ErrAPIResourceInvalid, errors.New("situationInstanceId does not belong to situationId"))
				return
			}

			for key, param := range situationInstance.Parameters {
				placeholders[key] = param
			}
		}
	}

	if request.FactParams != nil {
		for key, param := range request.FactParams {
			placeholders[key] = param
		}
	}

	if request.HitsOnly {
		f.Intent.Operator = engine.Select
	}

	t := time.Now().Truncate(1 * time.Second).UTC()

	data, err = h.executeCached(t, f, placeholders, request.Nhit, request.Offset, *request.Debug)
	if errors.Is(err, errTooManyExecutions) {
		// Not logged: it would flood the logs under overload, rejections are counted in the stats
		w.Header().Set("Retry-After", "1")
		httputil.Error(w, r, httputil.ErrAPITooManyRequests, nil)
		return
	}
	if err != nil {
		zap.L().Error("Cannot execute fact", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIElasticSelectFailed, err)
		return
	}

	httputil.JSON(w, r, data)
}

// executeCached returns the cached result of an identical execution if there is one, and executes
// the fact otherwise. Identical concurrent calls share a single execution.
// The returned data may be shared between requests and must not be modified.
func (h *FactExecuteHandler) executeCached(ti time.Time, f engine.Fact, parameters map[string]interface{},
	nhit int, offset int, debug bool) (*reader.WidgetData, error) {

	run := func() (*reader.WidgetData, error) {
		running, ok := h.acquire()
		if !ok {
			return nil, errTooManyExecutions
		}
		defer h.running.Add(-1)
		for peak := h.peakRunning.Load(); running > peak; peak = h.peakRunning.Load() {
			if h.peakRunning.CompareAndSwap(peak, running) {
				break
			}
		}
		return h.execute(ti, f, 0, 0, parameters, nhit, offset, !debug)
	}
	uncached := func() (*reader.WidgetData, error) {
		data, err := run()
		if errors.Is(err, errTooManyExecutions) {
			h.stats.rejected.Add(1)
		} else {
			h.stats.misses.Add(1)
		}
		return data, err
	}
	if h.cache == nil {
		return uncached()
	}

	// The key must be built before the execution, which may modify the fact
	key, err := factExecuteCacheKey(ti.Truncate(h.ttl), f, parameters, nhit, offset, debug)
	if err != nil {
		zap.L().Warn("Cannot build fact cache key, executing without cache", zap.Int64("factid", f.ID), zap.Error(err))
		return uncached()
	}
	if data, found := h.lookup(key); found {
		h.stats.hits.Add(1)
		return data, nil
	}

	// The function given to Do only runs for the first of the concurrent identical requests:
	// these variables stay false for the others
	var executed, foundLate bool
	do := func() (interface{}, error) {
		value, err, _ := h.group.Do(key, func() (interface{}, error) {
			// An identical execution may have completed since the first lookup
			if data, found := h.lookup(key); found {
				foundLate = true
				return data, nil
			}
			executed = true
			data, err := run()
			if err == nil && data != nil {
				h.store(key, data)
			}
			return data, err
		})
		return value, err
	}
	value, err := do()
	if errors.Is(err, errTooManyExecutions) && !executed {
		// The rejection of the request which ran the shared execution must not reject the
		// identical requests waiting for it: they try once more, in a new shared execution
		value, err = do()
	}
	switch {
	case errors.Is(err, errTooManyExecutions):
		h.stats.rejected.Add(1)
	case executed:
		h.stats.misses.Add(1)
	case foundLate:
		h.stats.hits.Add(1)
	default:
		h.stats.shared.Add(1)
	}
	if err != nil {
		return nil, err
	}
	data, _ := value.(*reader.WidgetData)
	return data, nil
}

// acquire reserves an execution slot and returns the number of executions in progress, including
// this one. It never increments running above maxConcurrent, so a rejected request does not
// occupy a slot, even transiently. The caller must decrement running once done if ok.
func (h *FactExecuteHandler) acquire() (running int64, ok bool) {
	if h.maxConcurrent <= 0 {
		return h.running.Add(1), true
	}
	for {
		current := h.running.Load()
		if current >= h.maxConcurrent {
			return current, false
		}
		if h.running.CompareAndSwap(current, current+1) {
			return current + 1, true
		}
	}
}

// store caches a result, unless it is too large or the cache is full
func (h *FactExecuteHandler) store(key string, data *reader.WidgetData) {
	switch {
	case len(data.Hits) > h.maxHits:
		h.stats.notStoredTooMany.Add(1)
	case h.tooBig(data):
		h.stats.notStoredTooBig.Add(1)
	case h.cache.Count() >= h.maxEntries:
		h.stats.notStoredFull.Add(1)
	default:
		h.cache.Set(key, data)
	}
}

// tooBig reports whether a result is larger than maxBytes once encoded in JSON, which is an estimate
// of its size in memory. Unlike the number of hits, it also covers the aggregations and their buckets.
func (h *FactExecuteHandler) tooBig(data *reader.WidgetData) bool {
	if h.maxBytes <= 0 {
		return false
	}
	raw, err := json.Marshal(data)
	return err != nil || len(raw) > h.maxBytes
}

func (h *FactExecuteHandler) lookup(key string) (*reader.WidgetData, bool) {
	// GetSimple, unlike Get, does not extend the life of the item: a result requested
	// continuously must still expire
	value, found := h.cache.GetSimple(key)
	if !found {
		return nil, false
	}
	data, ok := value.(*reader.WidgetData)
	return data, ok
}

// factExecuteCacheKey hashes everything the result depends on. The execution time, which sets
// the relative date ranges and the indices, is replaced by the start of its time bucket: a cached
// result is only served to requests of the same bucket, so it is never reused across a bucket
// boundary (e.g. a day or an hour when the ttl divides it), and staleness stays bounded by the ttl.
// The fact definition is part of the key, so that an update of the fact is applied immediately.
func factExecuteCacheKey(bucket time.Time, f engine.Fact, parameters map[string]interface{}, nhit int, offset int, debug bool) (string, error) {
	raw, err := json.Marshal([]interface{}{bucket.UTC(), f, parameters, nhit, offset, debug})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// BuildAndExecuteFact godoc
//
//	@Summary		Execute a fact with a given timestamp
//	@Description	Execute a fact with a given timestamp
//	@Tags			Facts
//	@Consumme		json
//	@Produce		json
//	@Param			fact			body	engine.Fact	true	"Fact definition (json)"
//	@Param			time			query	string		true	"Timestamp used for the fact execution"
//	@Param			nhit			query	int			false	"Hit per page"
//	@Param			offset			query	int			false	"Offset number"
//	@Param			placeholders	query	string		false	"Placeholders (format key1:value1,key2:value2)"
//	@Param			debug			query	string		false	"Debug true/false"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	reader.WidgetData	"Widget Data"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Router			/engine/facts/build-and-execute [post]
func BuildAndExecuteFact(w http.ResponseWriter, r *http.Request) {

	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, permissions.All, permissions.ActionCreate)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	debug := false
	_debug := r.URL.Query().Get("debug")
	if _debug == "true" {
		debug = true
	}

	t, err := ParseTime(r.URL.Query().Get("time"))
	if err != nil {
		zap.L().Error("Parse input time", zap.Error(err), zap.String("rawTime", r.URL.Query().Get("time")))
		httputil.Error(w, r, httputil.ErrAPIParsingDateTime, err)
		return
	}

	nhit, err := ParseInt(r.URL.Query().Get("nhit"))
	if err != nil {
		zap.L().Error("Parse input nhit", zap.Error(err), zap.String("rawNhit", r.URL.Query().Get("nhit")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	offset, err := ParseInt(r.URL.Query().Get("offset"))
	if err != nil {
		zap.L().Error("Parse input offset", zap.Error(err), zap.String("raw offset", r.URL.Query().Get("offset")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	placeholders, err := QueryParamToOptionalKeyValues(r, "placeholders", make(map[string]interface{}))
	if err != nil {
		zap.L().Error("Parse input placeholders", zap.Error(err), zap.String("raw placeholders", r.URL.Query().Get("placeholders")))
		httputil.Error(w, r, httputil.ErrAPIParsingKeyValue, err)
		return
	}

	var newFact engine.Fact
	err = json.NewDecoder(r.Body).Decode(&newFact)
	if err != nil {
		zap.L().Warn("Fact definition json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return
	}

	if ok, err := newFact.IsValid(); !ok {
		zap.L().Warn("Fact definition json is invalid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	if debug {
		zap.L().Debug("Debugging fact", zap.Any("newFact", newFact))
	}

	item, err := fact.ExecuteFact(t, newFact, 0, 0, placeholders, nhit, offset, false)
	if err != nil {
		zap.L().Error("Cannot execute fact", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIElasticSelectFailed, err)
		return
	}

	httputil.JSON(w, r, item)
}

// GetFactHits godoc
//
//	@Id				GetFactHits
//
//	@Summary		Execute a fact and restitue the hits
//	@Description	Execute a fact and restitue the hits (This route is deprecated. Please use POST /engine/facts/execute instead.)
//	@Tags			Facts
//	@Produce		json
//	@Param			id					path	string	true	"Fact ID"
//	@Param			time				query	string	true	"Timestamp used for the fact execution"
//	@Param			nhit				query	int		false	"Hit per page"
//	@Param			offset				query	int		false	"Offset number"
//	@Param			situationId			query	string	false	"Situation Id, necessary if the fact is template"
//	@Param			situationInstanceId	query	string	false	"Situation instance Id if applicable"
//	@Param			debug				query	string	false	"Debug true/false"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	reader.WidgetData	"Widget Data"
//	@Failure		400	{object}	httputil.APIError	"Bad Request"
//	@Deprecated		true
//	@Router			/engine/facts/{id}/hits [get]
//
// Deprecated: Use ExecuteFactOrGetHits instead.
func GetFactHits(w http.ResponseWriter, r *http.Request) {

	t, err := ParseTime(r.URL.Query().Get("time"))
	if err != nil {
		zap.L().Error("Parse input time", zap.Error(err), zap.String("rawTime", r.URL.Query().Get("time")))
		httputil.Error(w, r, httputil.ErrAPIParsingDateTime, err)
		return
	}

	nhit, err := ParseInt(r.URL.Query().Get("nhit"))
	if err != nil {
		zap.L().Error("Parse input nhit", zap.Error(err), zap.String("rawNhit", r.URL.Query().Get("nhit")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	offset, err := ParseInt(r.URL.Query().Get("offset"))
	if err != nil {
		zap.L().Error("Parse input offset", zap.Error(err), zap.String("raw offset", r.URL.Query().Get("offset")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	factParameters, err := ParseFactParameters(r.URL.Query().Get("factParameters"))
	if err != nil {
		zap.L().Error("Parse input FactParameters", zap.Error(err), zap.String("raw offset", r.URL.Query().Get("factParameters")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	id := chi.URLParam(r, "id")
	var f engine.Fact
	var found bool

	idFact, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		zap.L().Warn("Error on parsing fact id", zap.String("factID", id), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	f, found, err = fact.R().Get(idFact)
	if err != nil {
		zap.L().Error("Error while fetching fact", zap.String("factid", id), zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}
	if !found {
		zap.L().Warn("Fact does not exists", zap.String("factid", id))
		httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
		return
	}

	if f.Dimensions != nil {
		zap.L().Warn("Fact does have dimensions", zap.String("factid", id))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, fmt.Errorf("service not supported on fact with dimensions"))
		return
	}

	if f.IsObject {
		zap.L().Warn("Fact is an object fact", zap.String("factid", id))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, fmt.Errorf("service not supported on fact object"))
		return
	}

	// Might be a security Issue (because we lookup for the fact ID / Name before any control)
	// Should be better to just remove the "lookup by name" feature (which is not used anymore, and has no sense in this API)
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, strconv.FormatInt(idFact, 10), permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return
	}

	var data *reader.WidgetData
	placeholders := make(map[string]interface{})

	if f.IsTemplate {
		idSituationStr := r.URL.Query().Get("situationId")
		idSituation, err := strconv.ParseInt(idSituationStr, 10, 64)
		if err != nil {
			zap.L().Warn("Parse input situationId", zap.Error(err), zap.String("rawsituationId", r.URL.Query().Get("situationId")))
			httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
			return
		}

		situationn, found, err := situation2.R().Get(idSituation, gvalParsingEnabled(r.URL.Query()))
		if err != nil {
			zap.L().Error("Cannot retrieve situation", zap.Int64("situationID", idSituation), zap.Error(err))
			httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
			return
		}
		if !found {
			zap.L().Warn("Situation does not exists", zap.Int64("situationID", idSituation))
			httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
			return
		}

		var situationInstance situation2.TemplateInstance
		situationInstanceIDStr := r.URL.Query().Get("situationInstanceId")
		if situationInstanceIDStr != "" {
			situationInstanceID, err := strconv.ParseInt(situationInstanceIDStr, 10, 64)
			if err != nil {
				zap.L().Warn("Parse input situationInstanceId", zap.Error(err), zap.String("rawSituationInstanceId", r.URL.Query().Get("situationInstanceId")))
				httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
				return
			}

			situationInstance, found, err = situation2.R().GetTemplateInstance(situationInstanceID)
			if err != nil {
				zap.L().Error("Cannot retrieve situation Instance", zap.Int64("situationInstanceID", situationInstanceID), zap.Error(err))
				httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
				return
			}
			if !found {
				zap.L().Warn("Situation Instance does not exists", zap.Int64("situationInstanceID", situationInstanceID))
				httputil.Error(w, r, httputil.ErrAPIDBResourceNotFound, err)
				return
			}
		}

		for key, param := range situationn.Parameters {
			placeholders[key] = param
		}

		for key, param := range situationInstance.Parameters {
			placeholders[key] = param
		}

	}

	// parameters entered from the front-ends
	for key, param := range factParameters {
		placeholders[key] = param
	}

	// Change the behaviour of the Fact
	f.Intent.Operator = engine.Select

	data, err = fact.ExecuteFact(t, f, 0, 0, placeholders, nhit, offset, false)
	if err != nil {
		zap.L().Error("Cannot execute fact", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIElasticSelectFailed, err)
		return
	}

	httputil.JSON(w, r, data)
}

// FactToESQuery godoc
//
//	@Id				FactToESQuery
//
//	@Summary		Execute a fact with a given timestamp
//	@Description	Execute a fact with a given timestamp (This route is deprecated. Please use POST /engine/facts/es instead, with the situation and instance parameters passed as factParameters.)
//	@Tags			Facts
//	@Produce		json
//	@Param			id				path	int	true	"Fact ID"
//	@Param			byName			query	string	false	"Find fact by it's name"
//	@Param			situationid		query	int	false	"Optional SituationID"
//	@Param			instanceid		query	int	false	"Optional InstanceID"
//	@Param			time			query	string	true	"Timestamp used for the fact execution"
//	@Param			nhit			query	int		false	"Hit per page"
//	@Param			offset			query	int		false	"Offset number"
//	@Param			placeholders	query	string	false	"Placeholders (format: key1:value1,key2:value2)"
//	@Param			debug			query	string	false	"Debug true/false"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	map[string]interface{}	"Status OK"
//	@Failure		400	{object}	httputil.APIError		"Bad Request"
//	@Deprecated		true
//	@Router			/engine/facts/{id}/es [get]
//
// Deprecated: Use BuildFactESQuery instead.
func FactToESQuery(w http.ResponseWriter, r *http.Request) {

	debug := false
	_debug := r.URL.Query().Get("debug")
	if _debug == "true" {
		debug = true
	}

	t, err := ParseTime(r.URL.Query().Get("time"))
	if err != nil {
		zap.L().Error("Parse input time", zap.Error(err), zap.String("rawTime", r.URL.Query().Get("time")))
		httputil.Error(w, r, httputil.ErrAPIParsingDateTime, err)
		return
	}

	nhit, err := ParseInt(r.URL.Query().Get("nhit"))
	if err != nil {
		zap.L().Error("Parse input nhit", zap.Error(err), zap.String("rawNhit", r.URL.Query().Get("nhit")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	offset, err := ParseInt(r.URL.Query().Get("offset"))
	if err != nil {
		zap.L().Error("Parse input offset", zap.Error(err), zap.String("raw offset", r.URL.Query().Get("offset")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	placeholders, err := QueryParamToOptionalKeyValues(r, "placeholders", make(map[string]interface{}))
	if err != nil {
		zap.L().Warn("Parse input placeholders", zap.Error(err), zap.String("raw placeholders", r.URL.Query().Get("placeholders")))
		httputil.Error(w, r, httputil.ErrAPIParsingKeyValue, err)
		return
	}

	situationid, err := ParseInt(r.URL.Query().Get("situationid"))
	if err != nil {
		zap.L().Error("Parse input situationid", zap.Error(err), zap.String("rawsituationid", r.URL.Query().Get("situationid")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	instanceid, err := ParseInt(r.URL.Query().Get("instanceid"))
	if err != nil {
		zap.L().Error("Parse input instanceid", zap.Error(err), zap.String("rawinstanceid", r.URL.Query().Get("instanceid")))
		httputil.Error(w, r, httputil.ErrAPIParsingInteger, err)
		return
	}

	byName := false
	_byName := r.URL.Query().Get("byName")
	if _byName == "true" {
		byName = true
	}

	id := chi.URLParam(r, "id")
	f, apiError, err := lookupFact(byName, id)
	if err != nil {
		httputil.Error(w, r, apiError, err)
		return
	}

	parameters, apiError, err := situationParameters(int64(situationid), int64(instanceid))
	if err != nil {
		httputil.Error(w, r, apiError, err)
		return
	}

	for k, v := range placeholders {
		parameters[k] = v
	}

	zap.L().Debug("Use elasticsearch to resolve query")
	if debug {
		zap.L().Debug("Debugging fact", zap.Any("f", f))
	}

	source, err := factToSearchRequest(f, t, parameters, nhit, offset)
	if err != nil {
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	httputil.JSON(w, r, source)
}

// BuildFactESQuery godoc
//
//	@Id				BuildFactESQuery
//
//	@Summary		Build the Elasticsearch query of a fact definition
//	@Description	Build the Elasticsearch query of a fact definition, which does not need to be saved.
//	@Description	Its condition variables are only resolved with factParameters: for a situation context, pass the situation then instance parameters there.
//	@Tags			Facts
//	@Accept			json
//	@Produce		json
//	@Param			request	body	model.FactESQueryReq	true	"Fact definition, time and fact parameters"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{object}	map[string]interface{}	"Elasticsearch search request"
//	@Failure		400	{object}	httputil.APIError		"Bad Request"
//	@Router			/engine/facts/es [post]
func BuildFactESQuery(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeFactESQueryReq(w, r)
	if !ok {
		return
	}

	source, err := factToSearchRequest(request.Fact, *request.Time, request.FactParams, request.Nhit, request.Offset)
	if err != nil {
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return
	}

	httputil.JSON(w, r, source)
}

// ScanFactESQueryVariables godoc
//
//	@Id				ScanFactESQueryVariables
//
//	@Summary		List the variables a fact definition needs to build its Elasticsearch query
//	@Description	List the variables read by the condition of a fact definition and resolved neither by the date keywords,
//	@Description	the global variables nor factParameters.
//	@Tags			Facts
//	@Accept			json
//	@Produce		json
//	@Param			request	body	model.FactESQueryReq	true	"Fact definition, time and fact parameters"
//	@Security		Bearer
//	@Security		ApiKeyAuth
//	@Success		200	{array}		evaluator.FactVariable	"Missing variables, sorted by name"
//	@Failure		400	{object}	httputil.APIError		"Bad Request"
//	@Router			/engine/facts/es/variables [post]
func ScanFactESQueryVariables(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeFactESQueryReq(w, r)
	if !ok {
		return
	}

	globals, err := variablesconfig.R().GetAllAsMap()
	if err != nil {
		zap.L().Error("Cannot retrieve global variables", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDBSelectFailed, err)
		return
	}

	// Same precedence as the expression evaluation: global variables, then date keywords, then the fact parameters
	known := make(map[string]interface{}, len(globals)+len(request.FactParams))
	for k, v := range globals {
		known[k] = v
	}
	for k, v := range expression.GetDateKeywords(*request.Time) {
		known[k] = v
	}
	for k, v := range request.FactParams {
		known[k] = v
	}

	httputil.JSON(w, r, evaluator.ScanFactConditionVariables(request.Fact.Condition, known))
}

// decodeFactESQueryReq decodes and checks a FactESQueryReq.
// It writes the error response itself and returns false on failure.
func decodeFactESQueryReq(w http.ResponseWriter, r *http.Request) (model.FactESQueryReq, bool) {
	userCtx, _ := GetUserFromContext(r)
	if !userCtx.HasPermission(permissions.New(permissions.TypeFact, permissions.All, permissions.ActionGet)) {
		httputil.Error(w, r, httputil.ErrAPISecurityNoPermissions, errors.New("missing permission"))
		return model.FactESQueryReq{}, false
	}

	var request model.FactESQueryReq
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		zap.L().Warn("Fact ES query request json decode", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIDecodeJSONBody, err)
		return model.FactESQueryReq{}, false
	}

	if err := request.Process(); err != nil {
		zap.L().Warn("Fact ES query request is invalid", zap.Error(err))
		httputil.Error(w, r, httputil.ErrAPIResourceInvalid, err)
		return model.FactESQueryReq{}, false
	}

	return request, true
}

// situationParameters returns the parameters of a situation, overridden by those of one of its instances when it is a template.
// A zero situationID returns no parameter, and an instanceID is ignored for a situation which is not a template.
func situationParameters(situationID int64, instanceID int64) (map[string]interface{}, httputil.APIError, error) {
	parameters := make(map[string]interface{})
	if situationID == 0 {
		return parameters, httputil.APIError{}, nil
	}

	s, found, err := situation2.R().Get(situationID)
	if err != nil {
		return nil, httputil.ErrAPIDBSelectFailed, err
	}
	if !found {
		return nil, httputil.ErrAPIDBResourceNotFound, fmt.Errorf("situation not found with id %d", situationID)
	}
	for k, v := range s.Parameters {
		parameters[k] = v
	}

	if s.IsTemplate && instanceID != 0 {
		template, found, err := situation2.R().GetTemplateInstance(instanceID)
		if err != nil {
			return nil, httputil.ErrAPIDBSelectFailed, err
		}
		if !found {
			return nil, httputil.ErrAPIDBResourceNotFound, fmt.Errorf("situation instance not found with id %d", instanceID)
		}
		for k, v := range template.Parameters {
			parameters[k] = v
		}
	}
	return parameters, httputil.APIError{}, nil
}

// factToSearchRequest contextualizes the fact (placeholders, timezones) and converts it into an Elasticsearch search request
func factToSearchRequest(f engine.Fact, t time.Time, parameters map[string]interface{}, nhit int, offset int) (*search.Request, error) {
	f.ContextualizeDimensions(t)
	if err := f.ContextualizeCondition(t, parameters); err != nil {
		return nil, err
	}

	source, err := elasticsearch.ConvertFactToSearchRequestV8(f, t, parameters)
	if err != nil {
		zap.L().Error("Cannot convert fact to search request", zap.Error(err), zap.Any("fact", f))
		return nil, err
	}

	source.Size = &nhit
	source.From = &offset

	zap.L().Info("Debugging final elastic query", zap.Any("query", source))
	return source, nil
}

func lookupFact(byName bool, id string) (engine.Fact, httputil.APIError, error) {
	var f engine.Fact
	var err error
	var found bool
	if byName {
		f, found, err = fact.R().GetByName(id)
		if err != nil {
			zap.L().Error("Error while fetching fact", zap.String("factid", id), zap.Error(err))
			return engine.Fact{}, httputil.ErrAPIDBSelectFailed, err
		}
		if !found {
			zap.L().Warn("Fact does not exists", zap.String("factid", id))
			return engine.Fact{}, httputil.ErrAPIDBResourceNotFound, fmt.Errorf("fact not found with name %s", id)
		}
	} else {
		idFact, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			zap.L().Warn("Error on parsing fact id", zap.String("factID", id), zap.Error(err))
			return engine.Fact{}, httputil.ErrAPIParsingInteger, err
		}
		f, found, err = fact.R().Get(idFact)
		if err != nil {
			zap.L().Error("Error while fetching fact", zap.Int64("factid", idFact), zap.Error(err))
			return engine.Fact{}, httputil.ErrAPIDBSelectFailed, err
		}
		if !found {
			zap.L().Warn("Fact does not exists", zap.String("factid", id))
			return engine.Fact{}, httputil.ErrAPIDBResourceNotFound, fmt.Errorf("fact not found with id %d", idFact)
		}
	}
	return f, httputil.APIError{}, nil
}
